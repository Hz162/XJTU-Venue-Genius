package auth

import (
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
)

var (
	fpMu            sync.Mutex
	cachedVisitorID string
)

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
		"mac":      firstMAC(),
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

func firstMAC() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "00:00:00:00:00:00"
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if mac := iface.HardwareAddr.String(); mac != "" {
			return mac
		}
	}
	return "00:00:00:00:00:00"
}
