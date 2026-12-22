package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCloudStateRoundTrip(t *testing.T) {
	root := t.TempDir()
	s, err := openStore(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.setMeta("cloud-test", "preserved"); err != nil {
		t.Fatal(err)
	}

	var bundle []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			bundle, err = io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "read failed", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			if len(bundle) == 0 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(bundle)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	t.Setenv(cloudStateURLEnv, server.URL)

	c, enabled, err := cloudStateFromEnv()
	if err != nil || !enabled {
		t.Fatalf("cloud state config: enabled=%v err=%v", enabled, err)
	}
	if err = uploadCloudState(context.Background(), s, c); err != nil {
		t.Fatal(err)
	}
	if len(bundle) == 0 {
		t.Fatal("cloud state upload was empty")
	}

	data := s.Root
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"monitor.db", "monitor.db-shm", "monitor.db-wal", "identity.key"} {
		_ = os.Remove(filepath.Join(data, name))
	}
	if err = restoreCloudState(data); err != nil {
		t.Fatal(err)
	}
	restored, err := openStore(data)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if got := restored.meta("cloud-test"); got != "preserved" {
		t.Fatalf("restored metadata = %q", got)
	}
}

func TestCloudStateMissingRemoteLeavesFreshDirectory(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	root := filepath.Join(t.TempDir(), "data")
	t.Setenv(cloudStateURLEnv, server.URL)
	if err := restoreCloudState(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("missing remote state created directory: %v", err)
	}
}

func TestCloudStateKeepsDataDirectoryFixed(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	s, err := openStore(root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	t.Setenv(cloudStateURLEnv, server.URL)
	c, rev := s.Config()
	c.Storage.DataDirectory = filepath.Join(t.TempDir(), "moved")
	if err = s.SaveConfig(c, rev, nil); err == nil {
		t.Fatal("Cloudflare mode allowed a data-directory migration")
	}
}

func TestCloudStateKeepsContainerEndpointFixed(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	s, err := openStore(root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	t.Setenv(cloudStateURLEnv, server.URL)
	c, rev := s.Config()
	c.Service.ListenPort = 18081
	if err = s.SaveConfig(c, rev, nil); err == nil {
		t.Fatal("Cloudflare mode allowed a non-container listener")
	}
}
