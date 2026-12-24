// fakehalyk runs the Halyk ePay emulator for local work: point the API and the
// worker at it with HALYK_URL.
package main

import (
	"log"
	"net/http"

	"kettik/internal/halyk/halyktest"
)

func main() {
	log.Print("Halyk ePay emulator on http://localhost:8090, terminal ", halyktest.Terminal)
	log.Fatal(http.ListenAndServe("127.0.0.1:8090", halyktest.New()))
}
