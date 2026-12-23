package main

import (
	"bytes"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatusLeavesOutMissingTunnels(t *testing.T) {
	body := ""
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HTFI_CA_FILE", ca)
	t.Setenv("HTFI_CONFIG_DIR", t.TempDir())
	for _, on := range []string{"true", "false"} {
		body = `{"services":{"deploys":true,"new_tunnels":true,"tunnel_traffic":true},"tunnels":` + on + `}`
		for _, args := range [][]string{{"status"}, {"status", "--json"}} {
			var out, errs bytes.Buffer
			if c := run(t.Context(), append(args, "--api", srv.URL), &out, &errs); c != 0 {
				t.Fatal(c, errs.String())
			}
			if !strings.Contains(out.String(), "deploys") {
				t.Error("no deploys line:", out.String())
			}
			if got := strings.Contains(out.String(), "traffic"); got != (on == "true") {
				t.Errorf("tunnels=%s %v: %s", on, args, out.String())
			}
		}
	}
}
