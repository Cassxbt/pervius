// Watch subscribes to the bridge's readings for a while and reports what
// arrived: how many, from which service processes, and any sequence
// numbers missing or repeated on the way through MQTT. With -set it first
// publishes a setpoint.
//
//	watch [-broker tcp://127.0.0.1:1883] [-for 10s] [-set 25000]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type reading struct {
	Seq        uint32 `json:"seq"`
	Pid        int32  `json:"pid"`
	ValueMC    int32  `json:"value_mc"`
	SetpointMC int32  `json:"setpoint_mc"`
	Bridge     struct {
		Reads      int `json:"reads"`
		Failures   int `json:"failures"`
		Reconnects int `json:"reconnects"`
		Restarts   int `json:"service_restarts"`
		Gaps       int `json:"gaps"`
		Duplicates int `json:"duplicates"`
	} `json:"bridge"`
}

func main() {
	broker := flag.String("broker", "tcp://127.0.0.1:1883", "MQTT broker")
	dur := flag.Duration("for", 10*time.Second, "how long to watch")
	set := flag.Int("set", 0, "setpoint to publish first, in thousandths of a degree")
	flag.Parse()

	var (
		mu       sync.Mutex
		received int
		missing  int
		repeated int
		pids     []int32
		last     reading
	)
	opts := mqtt.NewClientOptions().AddBroker(*broker).SetClientID("pervius-watch-" + strconv.Itoa(os.Getpid()))
	client := mqtt.NewClient(opts)
	if t := client.Connect(); t.Wait() && t.Error() != nil {
		fmt.Println("watch:", t.Error())
		os.Exit(1)
	}
	client.Subscribe("pervius/sensor", 1, func(_ mqtt.Client, m mqtt.Message) {
		var r reading
		if json.Unmarshal(m.Payload(), &r) != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		received++
		switch {
		case len(pids) == 0 || r.Pid != last.Pid:
			pids = append(pids, r.Pid)
		case r.Seq <= last.Seq:
			repeated++
		case r.Seq != last.Seq+1:
			missing += int(r.Seq - last.Seq - 1)
		}
		last = r
	}).Wait()
	if *set != 0 {
		client.Publish("pervius/sensor/setpoint", 1, false, strconv.Itoa(*set)).Wait()
	}
	time.Sleep(*dur)
	client.Disconnect(250)
	mu.Lock()
	defer mu.Unlock()
	fmt.Printf("watch: %d readings, service pids %v, missing %d, repeated %d; last value %.2f C, setpoint %.2f C; bridge %+v\n",
		received, pids, missing, repeated, float64(last.ValueMC)/1000, float64(last.SetpointMC)/1000, last.Bridge)
}
