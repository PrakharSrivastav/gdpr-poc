// Package keyclient calls the key service. The application never sees a key.
package keyclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Client struct{ base string }

func New(base string) Client { return Client{base} }

var httpClient = &http.Client{Timeout: 5 * time.Second}

func (c Client) call(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("key service: %w", err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("key service %s: %s: %s", path, res.Status, strings.TrimSpace(string(out)))
	}
	return out, nil
}

func (c Client) Encrypt(ctx context.Context, kind string, clear []byte) ([]byte, error) {
	return c.call(ctx, http.MethodPost, "/encrypt/"+kind, clear)
}

func (c Client) Decrypt(ctx context.Context, kind string, sealed []byte) ([]byte, error) {
	return c.call(ctx, http.MethodPost, "/decrypt/"+kind, sealed)
}

// Decrypts is the number of decrypt calls the service has seen since its start, over all kinds.
func (c Client) Decrypts(ctx context.Context) (int, error) {
	out, err := c.call(ctx, http.MethodGet, "/stats", nil)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			return 0, fmt.Errorf("key service stats: unexpected line %q", line)
		}
		n, err := strconv.Atoi(f[2])
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}
