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
		// Readings the broker did not confirm; counted after the reading
		// that carries the count was published.
		PublishFailures int `json:"publish_failures"`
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
		bad      int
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
	sub := client.Subscribe("pervius/sensor", 1, func(_ mqtt.Client, m mqtt.Message) {
		var r reading
		err := json.Unmarshal(m.Payload(), &r)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			bad++
			return
		}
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
	})
	if sub.Wait(); sub.Error() != nil {
		fmt.Println("watch: subscribe:", sub.Error())
		os.Exit(1)
	}
	fmt.Println("watch: subscribed")
	setGiven := false
	flag.Visit(func(f *flag.Flag) { setGiven = setGiven || f.Name == "set" })
	if setGiven {
		if t := client.Publish("pervius/sensor/setpoint", 1, false, strconv.Itoa(*set)); t.Wait() && t.Error() != nil {
			fmt.Println("watch: publish setpoint:", t.Error())
			os.Exit(1)
		}
	}
	time.Sleep(*dur)
	client.Disconnect(250)
	mu.Lock()
	defer mu.Unlock()
	fmt.Printf("watch: %d readings, service pids %v, missing %d, repeated %d; last value %.2f C, setpoint %.2f C; bridge %+v\n",
		received, pids, missing, repeated, float64(last.ValueMC)/1000, float64(last.SetpointMC)/1000, last.Bridge)
	if bad > 0 {
		fmt.Printf("watch: %d malformed readings\n", bad)
		os.Exit(1)
	}
}
