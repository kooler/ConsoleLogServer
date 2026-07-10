// Command cls-server runs the Console Log Server gateway: a multitenant HTTP
// front door for log ingestion (proxied to Loki) with an authenticated web UI.
// All configuration is read from the environment; see .env.example.
package main

import "github.com/kooler/consolelogserver/internal/server"

func main() {
	server.Run()
}
