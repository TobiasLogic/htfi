package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"time"
)

type client struct {
	base string
	http *http.Client
	long *http.Client
	ua   string
}

type apiError struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Message }

func newClient(base string) (*client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if f := os.Getenv("HTFI_CA_FILE"); f != "" {
		pem, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("HTFI_CA_FILE: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("HTFI_CA_FILE holds no PEM certificates")
		}
		tr.TLSClientConfig.RootCAs = pool
	}
	return &client{
		base: base,
		http: &http.Client{Transport: tr, Timeout: 30 * time.Second},
		long: &http.Client{Transport: tr},
		ua:   fmt.Sprintf("htfi/%s (%s/%s)", version, runtime.GOOS, runtime.GOARCH),
	}, nil
}

func (c *client) do(ctx context.Context, method, path, token string, body, out any) error {
	return c.send(ctx, c.http, method, path, token, body, out)
}

// doLong is do without the 30 second limit, for calls such as finalize that can take minutes on a big deploy.
func (c *client) doLong(ctx context.Context, method, path, token string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	return c.send(ctx, c.long, method, path, token, nil, out)
}

// put uploads one file. On failure it also returns how long the server asked the client to wait.
func (c *client) put(ctx context.Context, path, token string, body io.Reader, size int64) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.base+path, body)
	if err != nil {
		return 0, err
	}
	req.ContentLength = size
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.long.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, &apiError{Status: http.StatusBadGateway, Code: "network", Message: err.Error()}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 400 {
		return 0, nil
	}
	wait := time.Duration(0)
	if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 && n < 300 {
		wait = time.Duration(n) * time.Second
	}
	return wait, apiErrorFrom(resp, data)
}

func apiErrorFrom(resp *http.Response, data []byte) error {
	var env struct {
		Error *apiError `json:"error"`
	}
	if json.Unmarshal(data, &env) == nil && env.Error != nil {
		env.Error.Status = resp.StatusCode
		return env.Error
	}
	return &apiError{Status: resp.StatusCode, Code: "http_" + fmt.Sprint(resp.StatusCode), Message: fmt.Sprintf("server answered %s", resp.Status)}
}

func (c *client) send(ctx context.Context, hc *http.Client, method, path, token string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("can't reach %s: %w", c.base, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return apiErrorFrom(resp, data)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.Unmarshal(data, out)
}
