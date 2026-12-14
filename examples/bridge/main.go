// Bridge connects the native pervius-sensor service to MQTT. It reads the
// sensor over QNX message passing and publishes each reading to
// pervius/sensor; a setpoint published to pervius/sensor/setpoint is sent
// to the service. Either side may stop and come back: the bridge
// reconnects, and counts what it saw.
//
//	bridge [-broker tcp://127.0.0.1:1883] [-every 200ms]
package main

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/cassxbt/pervius/msg"
	mqtt "github.com/eclipse/paho.mqtt.golang"
)

const (
	service    = "pervius-sensor"
	sensorRead = 0x200
	sensorSet  = 0x201
	timeout    = 500 * time.Millisecond
)

// reading is struct sensor_reading in examples/sensor/sensor.h.
type reading struct {
	Seq        uint32 `json:"seq"`
	Pid        int32  `json:"pid"`
	ValueMC    int32  `json:"value_mc"`
	SetpointMC int32  `json:"setpoint_mc"`
}

// counts is what the bridge has seen since it started.
type counts struct {
	Reads      int `json:"reads"`
	Failures   int `json:"failures"`
	Reconnects int `json:"reconnects"`
	Restarts   int `json:"service_restarts"`
	Gaps       int `json:"gaps"`
	Duplicates int `json:"duplicates"`
}

func main() {
	broker := flag.String("broker", "tcp://127.0.0.1:1883", "MQTT broker")
	every := flag.Duration("every", 200*time.Millisecond, "read interval")
	flag.Parse()
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	log.Printf("bridge: pid %d", os.Getpid())

	setpoints := make(chan int32, 8)
	opts := mqtt.NewClientOptions().AddBroker(*broker).
		SetClientID("pervius-bridge-" + strconv.Itoa(os.Getpid())).
		SetAutoReconnect(true).SetConnectRetry(true).
		SetMaxReconnectInterval(2 * time.Second).
		SetOnConnectHandler(func(c mqtt.Client) {
			log.Printf("bridge: connected to %s", *broker)
			c.Subscribe("pervius/sensor/setpoint", 1, func(_ mqtt.Client, m mqtt.Message) {
				v, err := strconv.Atoi(string(m.Payload()))
				if err != nil {
					log.Printf("bridge: bad setpoint %q", m.Payload())
					return
				}
				setpoints <- int32(v)
			})
		}).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) {
			log.Printf("bridge: lost %s: %v", *broker, err)
		})
	client := mqtt.NewClient(opts)
	client.Connect()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	var (
		conn     *msg.Conn
		dialErr  string // the last failure to reach the service, logged once
		last     reading
		c        counts
		setpoint int32 // the last one asked for, restored if the service restarts
	)
	tick := time.NewTicker(*every)
	defer tick.Stop()
	for {
		select {
		case s := <-stop:
			log.Printf("bridge: %v, stopping: %+v", s, c)
			client.Disconnect(250)
			return
		case setpoint = <-setpoints:
			if conn == nil {
				log.Printf("bridge: setpoint %d waits for the service", setpoint)
				continue
			}
			if err := set(conn, setpoint); err != nil {
				log.Printf("bridge: setpoint %d: %v", setpoint, err)
				conn.Close()
				conn = nil
				continue
			}
			log.Printf("bridge: setpoint %d sent", setpoint)
		case <-tick.C:
			if conn == nil {
				var err error
				if conn, err = msg.Dial(service); err != nil {
					c.Failures++
					if err.Error() != dialErr {
						dialErr = err.Error()
						log.Printf("bridge: %v", err)
					}
					continue
				}
				dialErr = ""
				c.Reconnects++
				log.Printf("bridge: connected to %s", service)
			}
			var r reading
			reply := make([]byte, 16)
			req := make([]byte, 4)
			binary.LittleEndian.PutUint16(req, sensorRead)
			if _, err := conn.SendTimeout(req, reply, timeout); err != nil {
				c.Failures++
				log.Printf("bridge: read: %v", err)
				conn.Close()
				conn = nil
				continue
			}
			r.Seq = binary.LittleEndian.Uint32(reply)
			r.Pid = int32(binary.LittleEndian.Uint32(reply[4:]))
			r.ValueMC = int32(binary.LittleEndian.Uint32(reply[8:]))
			r.SetpointMC = int32(binary.LittleEndian.Uint32(reply[12:]))
			c.Reads++
			switch {
			case last.Pid == 0:
			case r.Pid != last.Pid:
				c.Restarts++
				log.Printf("bridge: service restarted: pid %d -> %d", last.Pid, r.Pid)
				if setpoint != 0 && r.SetpointMC != setpoint {
					if err := set(conn, setpoint); err == nil {
						log.Printf("bridge: setpoint %d restored", setpoint)
					}
				}
			case r.Seq <= last.Seq:
				c.Duplicates++
			case r.Seq != last.Seq+1:
				c.Gaps += int(r.Seq - last.Seq - 1)
			}
			last = r
			payload, _ := json.Marshal(struct {
				reading
				Bridge counts `json:"bridge"`
			}{r, c})
			client.Publish("pervius/sensor", 1, false, payload)
		}
	}
}

func set(conn *msg.Conn, mc int32) error {
	m := make([]byte, 8)
	binary.LittleEndian.PutUint16(m, sensorSet)
	binary.LittleEndian.PutUint32(m[4:], uint32(mc))
	_, err := conn.SendTimeout(m, nil, timeout)
	return err
}
