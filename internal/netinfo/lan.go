package netinfo

import (
	"net"
	"sort"
	"strings"
)

// InterfaceAddr represents a candidate LAN IPv4 address on the host.
type InterfaceAddr struct {
	Name  string `json:"name"`
	IP    string `json:"ip"`
	Score int    `json:"-"`
}

var virtualKeywords = []string{
	"vethernet", "wsl", "hyper-v", "docker", "vmware", "virtualbox",
	"vbox", "tailscale", "zerotier", "loopback", "bluetooth", "wireguard",
	"nordlynx", "tap-", "tun", "npcap", "hamachi", "radmin", "cscotun",
}

// ListLANIPv4 returns active private IPv4 LAN addresses sorted by likelihood
// of being the primary Wi-Fi or Ethernet LAN interface.
func ListLANIPv4() []InterfaceAddr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var results []InterfaceAddr
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			ip4 := ip.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || !ip4.IsPrivate() {
				continue
			}
			results = append(results, InterfaceAddr{
				Name:  iface.Name,
				IP:    ip4.String(),
				Score: scoreInterface(iface.Name, ip4),
			})
		}
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].IP < results[j].IP
	})
	return results
}

func scoreInterface(name string, ip net.IP) int {
	lower := strings.ToLower(name)
	score := 0
	for _, kw := range virtualKeywords {
		if strings.Contains(lower, kw) {
			score -= 100
		}
	}
	if strings.Contains(lower, "wi-fi") || strings.Contains(lower, "wifi") || strings.Contains(lower, "wlan") || strings.Contains(lower, "wireless") {
		score += 50
	} else if strings.Contains(lower, "ethernet") || strings.Contains(lower, "lan") {
		score += 45
	}
	if ip[0] == 192 && ip[1] == 168 {
		score += 20
	} else if ip[0] == 10 {
		score += 15
	} else if ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31 {
		score += 10
	}
	return score
}

// IsPrivateOrLoopback returns true for RFC1918 private LAN, loopback, and link-local addresses.
func IsPrivateOrLoopback(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

// ExtractClientIP extracts the bare IP string from RemoteAddr ("ip:port" or "[ipv6]:port").
func ExtractClientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return strings.Trim(remoteAddr, "[]")
	}
	return strings.Trim(host, "[]")
}
