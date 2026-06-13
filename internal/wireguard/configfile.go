package wireguard

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func ensureParentDir(path string) error {
	return os.MkdirAll(filepath.Dir(path), 0o755)
}

func backupConfig(configPath, backupDir string, now time.Time) error {
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return err
	}

	content, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}

	name := fmt.Sprintf("wg0-%s.conf", now.UTC().Format("2006-01-02-15-04-05"))
	return os.WriteFile(filepath.Join(backupDir, name), content, 0o600)
}

func appendPeerBlock(content, peerBlock string) string {
	trimmed := strings.TrimRight(content, "\n")
	if trimmed == "" {
		return peerBlock + "\n"
	}
	return trimmed + "\n\n" + peerBlock + "\n"
}

func removePeerBlock(content, name string) (string, bool) {
	begin := "# BEGIN_PEER " + name
	end := "# END_PEER " + name

	start := strings.Index(content, begin)
	if start == -1 {
		return content, false
	}

	endIdx := strings.Index(content[start:], end)
	if endIdx == -1 {
		return content, false
	}
	endIdx += start + len(end)

	for endIdx < len(content) && (content[endIdx] == '\n' || content[endIdx] == '\r') {
		endIdx++
	}

	updated := content[:start] + content[endIdx:]
	updated = strings.TrimLeft(updated, "\n")
	updated = strings.TrimRight(updated, "\n")
	if updated != "" {
		updated += "\n"
	}

	return updated, true
}

func buildPeerBlock(name, publicKey, presharedKey, ipv4, ipv6 string) string {
	allowedIPs := ipv4
	if ipv6 != "" {
		allowedIPs += ", " + ipv6
	}

	return strings.Join([]string{
		"# BEGIN_PEER " + name,
		"[Peer]",
		"PublicKey = " + publicKey,
		"PresharedKey = " + presharedKey,
		"AllowedIPs = " + allowedIPs,
		"# END_PEER " + name,
	}, "\n")
}

func firstIP(network string) (string, error) {
	ip, ipNet, err := net.ParseCIDR(network)
	if err != nil {
		return "", err
	}

	masked := ip.Mask(ipNet.Mask)
	if ipv4 := masked.To4(); ipv4 != nil {
		masked = ipv4
	}

	base := make(net.IP, len(masked))
	copy(base, masked)
	incrementIP(base)
	ones, _ := ipNet.Mask.Size()
	return fmt.Sprintf("%s/%d", base.String(), ones), nil
}

func incrementIP(ip net.IP) {
	for i := len(ip) - 1; i >= 0; i-- {
		ip[i]++
		if ip[i] != 0 {
			return
		}
	}
}
