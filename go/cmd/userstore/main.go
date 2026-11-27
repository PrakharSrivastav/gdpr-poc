// Command userstore is a local stand-in for the system that holds the users. The product's database
// keeps no user table: an id in a record is turned into a person only by asking this service.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

const addr = ":8081"

type user struct {
	id, email string
	tenant    int64
}

// Invented users. Tenant 2 has no user for left.company@example.invalid: that person has left.
var users = []user{
	{"u-1001", "dana.dispatcher@example.invalid", 1},
	{"u-1002", "noor.planner@example.invalid", 1},
	{"u-2001", "kim.admin@example.invalid", 2},
	// Two users with one e-mail, to prove that the job stops. No stored row uses it.
	{"u-1003", "shared.mailbox@example.invalid", 1},
	{"u-1004", "shared.mailbox@example.invalid", 1},
}

type lookupRequest struct {
	Tenant int64    `json:"tenant"`
	Emails []string `json:"emails"`
}

type lookupResponse struct {
	Ids        map[string]string `json:"ids"`
	Duplicates []string          `json:"duplicates"`
}

// lookup answers the id of each e-mail that belongs to exactly one user of the tenant, letter case ignored.
// An e-mail with no user is left out of the answer. One with two or more users is named in "duplicates", so the
// caller can stop instead of guessing.
func lookup(w http.ResponseWriter, r *http.Request) {
	var req lookupRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	res := lookupResponse{Ids: map[string]string{}, Duplicates: []string{}}
	for _, e := range req.Emails {
		var found []string
		for _, u := range users {
			if u.tenant == req.Tenant && strings.EqualFold(u.email, e) {
				found = append(found, u.id)
			}
		}
		switch {
		case len(found) == 1:
			res.Ids[e] = found[0]
		case len(found) > 1:
			res.Duplicates = append(res.Duplicates, e)
		}
	}
	// Counts only: an e-mail address never goes into a log line.
	log.Printf("lookup: tenant=%d asked=%d answered=%d duplicates=%d", req.Tenant, len(req.Emails), len(res.Ids), len(res.Duplicates))
	json.NewEncoder(w).Encode(res)
}

func main() {
	health := flag.Bool("health", false, "ask the running service whether it is up, then exit")
	flag.Parse()
	if *health {
		c := http.Client{Timeout: 2 * time.Second}
		res, err := c.Get("http://127.0.0.1" + addr + "/health")
		if err != nil || res.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("POST /ids", lookup)
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("user store on %s", addr)
	log.Fatal(srv.ListenAndServe())
}
