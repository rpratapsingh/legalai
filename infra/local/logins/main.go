// Stand-ins for Microsoft's and Google's logins, for `make dev`.
package main

import (
	"log"
	"net/http"

	"legalai.local/legalai/libs/go/oidcstandin"
)

func main() {
	const at = "http://127.0.0.1:5558"
	m := http.NewServeMux()
	ms := &oidcstandin.Login{Title: "Not really Microsoft", URL: at + "/organizations/v2.0", Issuer: at + "/{tenantid}/v2.0", ClientID: "legalai", Fields: []string{"email", "tid"}}
	g := &oidcstandin.Login{Title: "Not really Google", URL: at + "/google", Issuer: at + "/google", ClientID: "legalai", Fields: []string{"email", "hd"}}
	m.Handle("/organizations/v2.0/", http.StripPrefix("/organizations/v2.0", ms.Handler()))
	m.Handle("/google/", http.StripPrefix("/google", g.Handler()))
	log.Fatal(http.ListenAndServe("127.0.0.1:5558", m))
}
