package kube

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"k8s.io/client-go/rest"
)

// useCachedToken short-circuits exec credential plugins (e.g. `aws eks get-token`,
// ~300ms per run) by caching the bearer token on disk (0600) until it expires.
// Anything unusual (client certs, cluster info, no expiry) falls back to client-go.
func useCachedToken(cfg *rest.Config) {
	ep := cfg.ExecProvider
	if ep == nil || ep.ProvideClusterInfo || os.Getenv("REEL_NO_TOKEN_CACHE") != "" {
		return
	}
	h := sha256.New()
	h.Write([]byte(cfg.Host + "\x00" + ep.Command + "\x00" + strings.Join(ep.Args, "\x00")))
	for _, e := range ep.Env {
		h.Write([]byte("\x00" + e.Name + "=" + e.Value))
	}
	h.Write([]byte("\x00" + os.Getenv("AWS_PROFILE")))
	file := filepath.Join(CacheDir(), "tokens", hex.EncodeToString(h.Sum(nil))[:24]+".json")

	type entry struct {
		Token  string    `json:"token"`
		Expiry time.Time `json:"expiry"`
	}
	var e entry
	if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &e) == nil &&
		e.Token != "" && time.Until(e.Expiry) > time.Minute {
		cfg.BearerToken, cfg.ExecProvider = e.Token, nil
		return
	}

	cmd := exec.Command(ep.Command, ep.Args...)
	cmd.Env = os.Environ()
	for _, v := range ep.Env {
		cmd.Env = append(cmd.Env, v.Name+"="+v.Value)
	}
	cmd.Env = append(cmd.Env, `KUBERNETES_EXEC_INFO={"apiVersion":"`+ep.APIVersion+`","kind":"ExecCredential","spec":{"interactive":false}}`)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, os.Stderr
	if cmd.Run() != nil {
		return // let client-go run it and report the error properly
	}
	var cred struct {
		Status struct {
			Token               string    `json:"token"`
			ExpirationTimestamp time.Time `json:"expirationTimestamp"`
		} `json:"status"`
	}
	if json.Unmarshal(out.Bytes(), &cred) != nil || cred.Status.Token == "" || cred.Status.ExpirationTimestamp.IsZero() {
		return
	}
	cfg.BearerToken, cfg.ExecProvider = cred.Status.Token, nil
	e = entry{Token: cred.Status.Token, Expiry: cred.Status.ExpirationTimestamp}
	if b, err := json.Marshal(e); err == nil {
		_ = os.MkdirAll(filepath.Dir(file), 0o700)
		_ = os.WriteFile(file, b, 0o600)
	}
}

// ForgetTokens drops cached tokens (used after a 401).
func ForgetTokens() { _ = os.RemoveAll(filepath.Join(CacheDir(), "tokens")) }

func CacheDir() string {
	if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "reel")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "reel")
}
