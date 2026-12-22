package main

// Cloudflare Containers do not provide a persistent volume.  This optional
// state bridge keeps the existing SQLite hub usable there by uploading a
// verified database/key bundle to a private Worker binding and restoring it
// before the first local open.  It is deliberately opt-in and has no effect
// on normal self-hosted deployments.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	cloudStateURLEnv      = "SYSTEM_MONITOR_CLOUD_STATE"
	cloudStateTokenEnv    = "SYSTEM_MONITOR_CLOUD_STATE_TOKEN"
	cloudStateIntervalEnv = "SYSTEM_MONITOR_CLOUD_STATE_INTERVAL"
	cloudStateMaxMBEnv    = "SYSTEM_MONITOR_CLOUD_STATE_MAX_MB"
	cloudStateDefaultInt  = 60 * time.Second
	cloudStateDefaultMax  = int64(90 << 20)
)

type cloudStateConfig struct {
	endpoint string
	token    string
	interval time.Duration
	maxBytes int64
}

func validateCloudRuntime(c Config, root string) error {
	_, enabled, err := cloudStateFromEnv()
	if err != nil || !enabled {
		return err
	}
	if c.Service.ListenAddress != "0.0.0.0" || c.Service.ListenPort != 18080 || c.Service.TLSMode != "proxy" {
		return errors.New("Cloudflare 模式必须使用 0.0.0.0:18080 和反向代理 HTTPS")
	}
	if !samePath(c.Storage.DataDirectory, root) {
		return errors.New("Cloudflare 模式必须使用固定的数据目录")
	}
	return nil
}

func cloudStateFromEnv() (cloudStateConfig, bool, error) {
	raw := strings.TrimSpace(os.Getenv(cloudStateURLEnv))
	if raw == "" {
		return cloudStateConfig{}, false, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return cloudStateConfig{}, false, errors.New("云端状态地址无效")
	}
	c := cloudStateConfig{endpoint: strings.TrimRight(u.String(), "/"), token: strings.TrimSpace(os.Getenv(cloudStateTokenEnv)), interval: cloudStateDefaultInt, maxBytes: cloudStateDefaultMax}
	if value := strings.TrimSpace(os.Getenv(cloudStateIntervalEnv)); value != "" {
		seconds, e := strconv.Atoi(value)
		if e != nil || seconds < 10 || seconds > 3600 {
			return cloudStateConfig{}, false, errors.New("云端状态同步间隔无效")
		}
		c.interval = time.Duration(seconds) * time.Second
	}
	if value := strings.TrimSpace(os.Getenv(cloudStateMaxMBEnv)); value != "" {
		mb, e := strconv.Atoi(value)
		if e != nil || mb < 1 || mb > 90 {
			return cloudStateConfig{}, false, errors.New("云端状态大小上限无效")
		}
		c.maxBytes = int64(mb) << 20
	}
	return c, true, nil
}

func cloudStateRequest(ctx context.Context, c cloudStateConfig, method string, body io.Reader, contentLength int64) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, method, c.endpoint, body)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	if contentLength >= 0 {
		r.ContentLength = contentLength
	}
	r.Header.Set("User-Agent", "system-monitor/"+version)
	r.Header.Set("Content-Type", "application/gzip")
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: noRedirect}
	return client.Do(r)
}

func restoreCloudState(root string) error {
	c, enabled, err := cloudStateFromEnv()
	if err != nil || !enabled {
		return err
	}
	dbPath, keyPath := filepath.Join(root, "monitor.db"), filepath.Join(root, "identity.key")
	dbExists, dbErr := fileExists(dbPath)
	keyExists, keyErr := fileExists(keyPath)
	if dbErr != nil || keyErr != nil {
		return errors.Join(dbErr, keyErr)
	}
	if dbExists || keyExists {
		// Never overwrite a local installation with a remote copy.  openStore
		// will provide the precise paired-key error for a partial local state.
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	resp, err := cloudStateRequest(ctx, c, http.MethodGet, nil, 0)
	if err != nil {
		return fmt.Errorf("读取云端监控状态失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("读取云端监控状态 HTTP %d", resp.StatusCode)
	}
	stage, err := os.MkdirTemp(filepath.Dir(root), ".cloud-state-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	bundle, err := os.CreateTemp(stage, "bundle-*.tgz")
	if err != nil {
		return err
	}
	bundlePath := bundle.Name()
	if _, err = io.Copy(bundle, io.LimitReader(resp.Body, c.maxBytes+1)); err != nil {
		bundle.Close()
		return err
	}
	if info, statErr := bundle.Stat(); statErr != nil || info.Size() > c.maxBytes {
		bundle.Close()
		return errors.New("云端监控状态超过大小上限")
	}
	if err = bundle.Close(); err != nil {
		return err
	}
	extracted := filepath.Join(stage, "files")
	if err = os.Mkdir(extracted, 0700); err != nil {
		return err
	}
	if err = extractCloudBundle(bundlePath, extracted, c.maxBytes); err != nil {
		return fmt.Errorf("云端监控状态校验失败: %w", err)
	}
	if err = validateBundle(extracted); err != nil {
		return fmt.Errorf("云端监控数据库校验失败: %w", err)
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return err
	}
	for _, name := range []string{"monitor.db", "identity.key"} {
		source := filepath.Join(extracted, name)
		dest := filepath.Join(root, name)
		if exists, e := fileExists(dest); e != nil {
			return e
		} else if exists {
			return errors.New("本地监控状态在恢复期间发生变化")
		}
		if err = copyExclusive(source, dest, 0600); err != nil {
			return err
		}
	}
	return nil
}

func fileExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

func extractCloudBundle(path, destination string, maxBytes int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(io.LimitReader(gz, maxBytes+1))
	seen := map[string]bool{}
	for {
		h, e := tr.Next()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return e
		}
		if h.Typeflag != tar.TypeReg || h.Name != "monitor.db" && h.Name != "identity.key" || seen[h.Name] || h.Size < 0 || h.Size > maxBytes {
			return errors.New("云端状态归档包含无效文件")
		}
		seen[h.Name] = true
		out, e := os.OpenFile(filepath.Join(destination, h.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, copyErr := io.CopyN(out, tr, h.Size)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if !seen["monitor.db"] || !seen["identity.key"] {
		return errors.New("云端状态归档缺少数据库或密钥")
	}
	return nil
}

func writeCloudBundle(s *Store, destination string, maxBytes int64) error {
	stage, err := os.MkdirTemp(s.Root, ".cloud-state-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	dbPath := filepath.Join(stage, "monitor.db")
	if err = s.SnapshotTo(dbPath); err != nil {
		return err
	}
	_ = os.Chmod(dbPath, 0600)
	if err = copyExclusive(filepath.Join(s.Root, "identity.key"), filepath.Join(stage, "identity.key"), 0600); err != nil {
		return err
	}
	if err = validateBundle(stage); err != nil {
		return err
	}
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(out)
	tarWriter := tar.NewWriter(gz)
	for _, name := range []string{"monitor.db", "identity.key"} {
		path := filepath.Join(stage, name)
		info, e := os.Stat(path)
		if e != nil {
			out.Close()
			return e
		}
		header, e := tar.FileInfoHeader(info, "")
		if e != nil {
			out.Close()
			return e
		}
		header.Name = name
		header.Mode = 0600
		if e = tarWriter.WriteHeader(header); e != nil {
			out.Close()
			return e
		}
		in, e := os.Open(path)
		if e != nil {
			out.Close()
			return e
		}
		_, e = io.Copy(tarWriter, in)
		in.Close()
		if e != nil {
			out.Close()
			return e
		}
	}
	if err = tarWriter.Close(); err == nil {
		err = gz.Close()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	info, err := os.Stat(destination)
	if err != nil {
		return err
	}
	if info.Size() > maxBytes {
		return errors.New("监控状态超过云端大小上限")
	}
	return nil
}

func uploadCloudState(ctx context.Context, s *Store, c cloudStateConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tmp, err := os.CreateTemp(s.Root, ".cloud-state-upload-*.tgz")
	if err != nil {
		return err
	}
	path := tmp.Name()
	if err = tmp.Close(); err != nil {
		os.Remove(path)
		return err
	}
	defer os.Remove(path)
	if err = os.Remove(path); err != nil {
		return err
	}
	if err = writeCloudBundle(s, path, c.maxBytes); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	resp, err := cloudStateRequest(ctx, c, http.MethodPut, f, info.Size())
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("写入云端监控状态 HTTP %d", resp.StatusCode)
	}
	return nil
}

func cloudStateLoop(ctx context.Context, s *Store) {
	c, enabled, err := cloudStateFromEnv()
	if err != nil {
		log.Printf("云端监控状态同步未启用：%v", err)
		return
	}
	if !enabled {
		return
	}
	log.Printf("已启用云端监控状态同步，间隔 %s", c.interval)
	upload := func() {
		uploadCtx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		if e := uploadCloudState(uploadCtx, s, c); e != nil {
			log.Printf("云端监控状态同步失败：%v", e)
		}
	}
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			upload()
			return
		case <-ticker.C:
			upload()
		}
	}
}
