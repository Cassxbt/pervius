module github.com/cassxbt/pervius/examples

go 1.26

require (
	github.com/cassxbt/pervius/msg v0.0.0
	github.com/eclipse/paho.mqtt.golang v1.5.1
)

require (
	github.com/gorilla/websocket v1.5.3 // indirect
	github.com/mochi-mqtt/server/v2 v2.7.9 // indirect
	github.com/rs/xid v1.4.0 // indirect
	golang.org/x/net v0.44.0 // indirect
	golang.org/x/sync v0.17.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/cassxbt/pervius/msg => ../msg

tool github.com/mochi-mqtt/server/v2/cmd
