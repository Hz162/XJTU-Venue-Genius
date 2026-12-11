package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

const deviceIDFileName = "device_id"

var (
	fpMu            sync.Mutex
	cachedVisitorID string
)

func isValidVisitorID(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// LoadOrCreateFingerprint returns a machine-stable CAS fpVisitorId persisted in
// configDir/device_id so switching Wi-Fi, Ethernet, VPN, or WSL interfaces never
// causes CAS to treat this PC as a brand-new device and re-trigger MFA/risk checks.
func LoadOrCreateFingerprint(configDir string) string {
	dir := strings.TrimSpace(configDir)
	if dir != "" {
		p := filepath.Join(dir, deviceIDFileName)
		if raw, err := os.ReadFile(p); err == nil {
			if id := strings.ToLower(strings.TrimSpace(string(raw))); isValidVisitorID(id) {
				return id
			}
		}
		id := GetFingerprint()
		if err := os.MkdirAll(dir, 0700); err == nil {
			tmp := p + ".tmp"
			if err := os.WriteFile(tmp, []byte(id+"\n"), 0600); err == nil {
				_ = os.Rename(tmp, p)
			}
		}
		return id
	}
	return GetFingerprint()
}

func GetFingerprint() string {
	fpMu.Lock()
	defer fpMu.Unlock()
	if cachedVisitorID != "" {
		return cachedVisitorID
	}
	info := map[string]string{
		"platform": runtime.GOOS + "/" + runtime.GOARCH,
		"hostname": hostname(),
		"numCPU":   fmt.Sprintf("%d", runtime.NumCPU()),
		"mac":      stableMAC(),
	}
	keys := make([]string, 0, len(info))
	for k := range info {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var sb strings.Builder
	for i, k := range keys {
		if i > 0 {
			sb.WriteByte('|')
		}
		sb.WriteString(k)
		sb.WriteByte(':')
		sb.WriteString(info[k])
	}
	sum := sha256.Sum256([]byte(sb.String()))
	cachedVisitorID = fmt.Sprintf("%x", sum)[:32]
	return cachedVisitorID
}

func hostname() string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "unknown"
}

func isLikelyVirtualInterface(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	for _, kw := range []string{
		"wintun", "utun", "tun", "tap", "vethernet", "hyper-v", "wsl",
		"docker", "br-", "veth", "tailscale", "wireguard", "clash",
		"mihomo", "meta", "zerotier", "vmware", "virtualbox", "vbox", "npcap",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// stableMAC selects a deterministic hardware MAC by ignoring interface enumeration
// order and excluding ephemeral VPN/TUN/virtual adapters whenever physical NICs exist.
func stableMAC() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "00:00:00:00:00:00"
	}
	var physical, fallback []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		mac := strings.ToLower(strings.TrimSpace(iface.HardwareAddr.String()))
		if mac == "" || mac == "00:00:00:00:00:00" {
			continue
		}
		fallback = append(fallback, mac)
		if !isLikelyVirtualInterface(iface.Name) {
			physical = append(physical, mac)
		}
	}
	if len(physical) > 0 {
		sort.Strings(physical)
		return physical[0]
	}
	if len(fallback) > 0 {
		sort.Strings(fallback)
		return fallback[0]
	}
	return "00:00:00:00:00:00"
}
