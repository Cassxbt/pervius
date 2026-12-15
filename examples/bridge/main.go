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
	"sync/atomic"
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

	// The setpoints the service accepts, as in examples/sensor/sensor.h.
	setpointMin = -100000
	setpointMax = 200000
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
	// Readings the broker did not confirm within the timeout.
	PublishFailures int `json:"publish_failures"`
}

func main() {
	broker := flag.String("broker", "tcp://127.0.0.1:1883", "MQTT broker")
	every := flag.Duration("every", 200*time.Millisecond, "read interval")
	flag.Parse()
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	log.Printf("bridge: pid %d", os.Getpid())

	// A setpoint is desired state, not a command queue: only the latest one
	// waits, so the MQTT callback never blocks while the service is away.
	setpoints := make(chan int32, 1)
	latest := func(v int32) {
		for {
			select {
			case setpoints <- v:
				return
			default:
				select {
				case <-setpoints:
				default:
				}
			}
		}
	}
	opts := mqtt.NewClientOptions().AddBroker(*broker).
		SetClientID("pervius-bridge-" + strconv.Itoa(os.Getpid())).
		SetAutoReconnect(true).SetConnectRetry(true).
		SetMaxReconnectInterval(2 * time.Second).
		SetOnConnectHandler(func(c mqtt.Client) {
			log.Printf("bridge: connected to %s", *broker)
			t := c.Subscribe("pervius/sensor/setpoint", 1, func(_ mqtt.Client, m mqtt.Message) {
				v, err := strconv.ParseInt(string(m.Payload()), 10, 32)
				if err != nil || v < setpointMin || v > setpointMax {
					log.Printf("bridge: bad setpoint %q", m.Payload())
					return
				}
				latest(int32(v))
			})
			go func() {
				if t.Wait(); t.Error() != nil {
					log.Printf("bridge: subscribe: %v", t.Error())
				}
			}()
		}).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) {
			log.Printf("bridge: lost %s: %v", *broker, err)
		})
	client := mqtt.NewClient(opts)
	client.Connect()

	// Stop at once, even while a send waits on a service that has stopped
	// answering.
	var snapshot atomic.Pointer[counts]
	snapshot.Store(&counts{})
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		s := <-stop
		log.Printf("bridge: %v, stopping: %+v", s, *snapshot.Load())
		client.Disconnect(250)
		os.Exit(0)
	}()

	var (
		conn     *msg.Conn
		dialErr  string // the last failure to reach the service, logged once
		last     reading
		c        counts
		setpoint int32 // the last one asked for, kept for a restarted service
		have     bool  // whether one has been asked for
		pending  bool  // whether the service may not have it yet
	)
	tick := time.NewTicker(*every)
	defer tick.Stop()
	for {
		select {
		case setpoint = <-setpoints:
			have, pending = true, true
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
			pending = false
			log.Printf("bridge: setpoint %d sent", setpoint)
		case <-tick.C:
			if conn == nil {
				var err error
				if conn, err = msg.Dial(service); err != nil {
					c.Failures++
					now := c
					snapshot.Store(&now)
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
				now := c
				snapshot.Store(&now)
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
				pending = true
			case r.Seq <= last.Seq:
				c.Duplicates++
			case r.Seq != last.Seq+1:
				c.Gaps += int(r.Seq - last.Seq - 1)
			}
			last = r
			// A service that restarted, or missed a setpoint sent while it
			// could not be reached, is given the last one asked for. Other
			// clients' setpoints are left alone.
			if have && pending {
				if r.SetpointMC == setpoint {
					pending = false
				} else if err := set(conn, setpoint); err == nil {
					pending = false
					log.Printf("bridge: setpoint %d restored", setpoint)
				}
			}
			payload, _ := json.Marshal(struct {
				reading
				Bridge counts `json:"bridge"`
			}{r, c})
			// A timeout, as when the broker is gone, counts as well as an error.
			if t := client.Publish("pervius/sensor", 1, false, payload); !t.WaitTimeout(timeout) || t.Error() != nil {
				c.PublishFailures++
			}
			now := c
			snapshot.Store(&now)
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
