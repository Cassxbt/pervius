// mqtt is a minimal MQTT 3.1.1 client using only the standard library. It
// connects to a broker, subscribes, publishes messages at QoS 0 and 1 to
// itself, and checks every payload and acknowledgement it gets back.
//
//	mqtt [-addr host:port] [-n messages] [-id client-id]
package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:1883", "broker address")
	n := flag.Int("n", 200, "messages per QoS level")
	id := flag.String("id", "pervius-check", "client identifier")
	flag.Parse()
	if err := run(*addr, *n, *id); err != nil {
		fmt.Fprintln(os.Stderr, "MQTT FAILED:", err)
		os.Exit(1)
	}
	fmt.Println("MQTT PASSED")
}

func run(addr string, n int, id string) error {
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	r := bufio.NewReader(conn)

	// CONNECT, clean session, keepalive 30 s.
	var vh []byte
	vh = appendString(vh, "MQTT")
	vh = append(vh, 4, 0x02, 0, 30)
	vh = appendString(vh, id)
	if err := writePacket(conn, 0x10, vh); err != nil {
		return err
	}
	typ, body, err := readPacket(r)
	if err != nil || typ != 0x20 || len(body) != 2 || body[1] != 0 {
		return fmt.Errorf("CONNACK: type %#x body %v err %v", typ, body, err)
	}
	fmt.Println("PASS connect", addr)

	topic := "pervius/" + id
	sub := []byte{0, 1}
	sub = appendString(sub, topic)
	sub = append(sub, 1)
	if err := writePacket(conn, 0x82, sub); err != nil {
		return err
	}
	typ, body, err = readPacket(r)
	if err != nil || typ != 0x90 || len(body) != 3 || body[2] != 1 {
		return fmt.Errorf("SUBACK: type %#x body %v err %v", typ, body, err)
	}
	fmt.Println("PASS subscribe at QoS 1")

	for qos := 0; qos <= 1; qos++ {
		start := time.Now()
		for i := 0; i < n; i++ {
			payload := fmt.Sprintf("qos%d message %d from QNX", qos, i)
			var p []byte
			p = appendString(p, topic)
			if qos == 1 {
				p = binary.BigEndian.AppendUint16(p, uint16(i+2))
			}
			p = append(p, payload...)
			if err := writePacket(conn, byte(0x30|qos<<1), p); err != nil {
				return err
			}
			if err := expectEcho(conn, r, topic, payload, qos, uint16(i+2)); err != nil {
				return fmt.Errorf("qos %d message %d: %w", qos, i, err)
			}
		}
		fmt.Printf("PASS %d QoS %d round trips (%s)\n", n, qos, time.Since(start).Round(time.Millisecond))
	}

	if err := writePacket(conn, 0xc0, nil); err != nil {
		return err
	}
	typ, _, err = readPacket(r)
	if err != nil || typ != 0xd0 {
		return fmt.Errorf("PINGRESP: type %#x err %v", typ, err)
	}
	fmt.Println("PASS ping")
	return writePacket(conn, 0xe0, nil)
}

// expectEcho reads packets until the broker delivers our own message back,
// answering and checking the QoS 1 acknowledgements on the way.
func expectEcho(conn net.Conn, r *bufio.Reader, topic, payload string, qos int, id uint16) error {
	gotAck, gotMsg := qos == 0, false
	for !gotAck || !gotMsg {
		typ, body, err := readPacket(r)
		if err != nil {
			return err
		}
		switch typ & 0xf0 {
		case 0x40: // PUBACK for our publish
			if len(body) != 2 || binary.BigEndian.Uint16(body) != id {
				return fmt.Errorf("PUBACK %v, want id %d", body, id)
			}
			gotAck = true
		case 0x30: // the broker delivering our message
			q := int(typ>>1) & 3
			tl := int(binary.BigEndian.Uint16(body))
			t := string(body[2 : 2+tl])
			rest := body[2+tl:]
			if q > 0 {
				pid := rest[:2]
				rest = rest[2:]
				if err := writePacket(conn, 0x40, pid); err != nil {
					return err
				}
			}
			if t != topic || string(rest) != payload || q != qos {
				return fmt.Errorf("got %q on %q at QoS %d, want %q at QoS %d", rest, t, q, payload, qos)
			}
			gotMsg = true
		default:
			return fmt.Errorf("unexpected packet type %#x", typ)
		}
	}
	return nil
}

func appendString(b []byte, s string) []byte {
	b = binary.BigEndian.AppendUint16(b, uint16(len(s)))
	return append(b, s...)
}

func writePacket(w io.Writer, header byte, body []byte) error {
	pkt := []byte{header}
	l := len(body)
	for {
		d := byte(l % 128)
		l /= 128
		if l > 0 {
			d |= 0x80
		}
		pkt = append(pkt, d)
		if l == 0 {
			break
		}
	}
	_, err := w.Write(append(pkt, body...))
	return err
}

func readPacket(r *bufio.Reader) (byte, []byte, error) {
	h, err := r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	l, mul := 0, 1
	for i := 0; ; i++ {
		d, err := r.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		l += int(d&0x7f) * mul
		if d&0x80 == 0 {
			break
		}
		if mul *= 128; i == 3 {
			return 0, nil, errors.New("bad remaining length")
		}
	}
	body := make([]byte, l)
	_, err = io.ReadFull(r, body)
	return h, body, err
}
