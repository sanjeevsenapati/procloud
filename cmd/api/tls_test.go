package main

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"procloud.io/procloud/internal/database/sqlite"
	"procloud.io/procloud/pkg/podman"
)

func TestProCloudHTTPSAndTLSCertificateGeneration(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "procloud_tls.db")

	// 1. Auto-generate self-signed SAN certificate & reuse on second call
	certPath, keyPath, err := ensureServerTLSCertificate("", "", dbPath)
	if err != nil {
		t.Fatalf("ensureServerTLSCertificate failed: %v", err)
	}
	certPath2, keyPath2, err := ensureServerTLSCertificate("", "", dbPath)
	if err != nil || certPath2 != certPath || keyPath2 != keyPath {
		t.Fatalf("expected existing valid cert to be reused: err=%v (%s vs %s)", err, certPath, certPath2)
	}

	tlsCfg, err := buildServerTLSConfig(certPath, keyPath)
	if err != nil {
		t.Fatalf("buildServerTLSConfig failed: %v", err)
	}

	// 2. Start real TLS httptest server backed by ProCloud Server
	db, err := sqlite.Open(sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer db.Close()
	repo := sqlite.NewRepository(db)
	srv := NewServer(db, repo, podman.NewMockRuntime())
	defer srv.lbSvc.StopAllProxies()
	srv.SetTLSStatus(true, 8443, certPath)

	ts := httptest.NewUnstartedServer(srv)
	ts.TLS = tlsCfg
	ts.StartTLS()
	defer ts.Close()

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	// Verify /api/v1/system/version over HTTPS + HSTS header
	resp, err := client.Get(ts.URL + "/api/v1/system/version")
	if err != nil {
		t.Fatalf("HTTPS GET /api/v1/system/version failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK over HTTPS, got %d", resp.StatusCode)
	}
	if hsts := resp.Header.Get("Strict-Transport-Security"); !strings.Contains(hsts, "max-age=31536000") {
		t.Errorf("expected HSTS header on HTTPS response, got %q", hsts)
	}

	body, _ := io.ReadAll(resp.Body)
	var ver map[string]any
	if err := json.Unmarshal(body, &ver); err != nil {
		t.Fatalf("unmarshal version: %v", err)
	}
	if ver["https_enabled"] != true || ver["https_port"] != float64(8443) {
		t.Errorf("unexpected TLS status in version response: %+v", ver)
	}

	// Verify HTTP -> HTTPS redirect helper
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "http://localhost:8080/api/v1/containers?tag=env:prod", nil)
	httpsRedirectHandler(8443).ServeHTTP(rec, req)
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "https://localhost:8443/api/v1/containers?tag=env:prod" {
		t.Errorf("unexpected HTTPS redirect: code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
}
