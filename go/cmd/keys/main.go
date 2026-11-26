// Command keys is a local stand-in for a cloud key service. It holds one AES-256 key per kind of
// personal data and encrypts or decrypts for the caller. A key never leaves this process.
// It does not authenticate the caller: it is reachable only inside the compose network.
package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

var kinds = []string{"email", "phone", "address", "national_id"}

const addr = ":8200"

type key struct {
	aead               cipher.AEAD
	encrypts, decrypts atomic.Int64
}

// loadKey reads the key of one kind and creates it on the first start.
func loadKey(dir, kind string) (cipher.AEAD, error) {
	path := filepath.Join(dir, kind+".key")
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		raw = make([]byte, 32)
		rand.Read(raw)
		err = os.WriteFile(path, raw, 0o600)
	}
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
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

	dir := os.Getenv("KEY_DIR")
	if dir == "" {
		log.Fatal("KEY_DIR is not set")
	}
	keys := map[string]*key{}
	for _, k := range kinds {
		aead, err := loadKey(dir, k)
		if err != nil {
			log.Fatalf("key %s: %v", k, err)
		}
		keys[k] = &key{aead: aead}
	}

	// serve runs one operation for one kind. No request or response body is ever logged.
	serve := func(op func(k *key, header, in []byte) ([]byte, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			kind := r.PathValue("kind")
			k, ok := keys[kind]
			if !ok {
				http.Error(w, "unknown kind", http.StatusNotFound)
				return
			}
			in, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
			if err != nil || len(in) == 0 {
				http.Error(w, "body must hold 1 byte to 64 KiB", http.StatusBadRequest)
				return
			}
			out, err := op(k, []byte("enc:v1:"+kind+":"), in)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(out)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("POST /encrypt/{kind}", serve(func(k *key, header, in []byte) ([]byte, error) {
		k.encrypts.Add(1)
		return k.aead.Seal(append([]byte{}, header...), nil, in, nil), nil
	}))
	mux.HandleFunc("POST /decrypt/{kind}", serve(func(k *key, header, in []byte) ([]byte, error) {
		k.decrypts.Add(1)
		sealed, ok := strings.CutPrefix(string(in), string(header))
		if !ok {
			return nil, errors.New("the ciphertext is of another kind")
		}
		// No additional data on purpose: a relabelled header must fail on the key alone.
		return k.aead.Open(nil, nil, []byte(sealed), nil)
	}))
	// Call counters since the start, so a demo can show that a masked read decrypts nothing.
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		for _, name := range kinds {
			fmt.Fprintf(w, "%s %d %d\n", name, keys[name].encrypts.Load(), keys[name].decrypts.Load())
		}
	})
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("key service on %s, kinds: %s", addr, strings.Join(kinds, ", "))
	log.Fatal(srv.ListenAndServe())
}
