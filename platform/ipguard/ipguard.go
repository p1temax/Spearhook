// Package ipguard centralizes IP/CIDR parsing and blacklist matching so the
// HTTP middleware and credential ingestion use the same rules.
package ipguard

import (
	"errors"
	"net"
	"net/netip"
	"strings"

	"gorm.io/gorm"
	"spearhook/models"
)

// reservedPrefixes are never blockable: private, loopback, link-local,
// unspecified, multicast and other non-public ranges. CIDRs that intersect
// any of these are rejected as well.
var reservedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

// Normalize returns the canonical form of an IP or CIDR.
func Normalize(value string) (string, error) {
	prefix, err := CandidatePrefix(value)
	if err != nil {
		return "", err
	}
	if strings.Contains(strings.TrimSpace(value), "/") {
		return prefix.Masked().String(), nil
	}
	return prefix.Addr().String(), nil
}

// CandidatePrefix parses an IP or CIDR into a prefix. A bare IP becomes a
// full-length prefix so overlap checks work uniformly.
func CandidatePrefix(value string) (netip.Prefix, error) {
	candidate := strings.TrimSpace(value)
	if candidate == "" {
		return netip.Prefix{}, errors.New("IP address is required")
	}
	if strings.Contains(candidate, "/") {
		prefix, err := netip.ParsePrefix(candidate)
		if err != nil {
			return netip.Prefix{}, errors.New("Invalid IP or CIDR")
		}
		return prefix.Masked(), nil
	}
	addr, err := netip.ParseAddr(candidate)
	if err != nil {
		return netip.Prefix{}, errors.New("Invalid IP or CIDR")
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

// IsReservedOrPrivate reports whether the candidate intersects a private or
// otherwise non-public range. The whole candidate is rejected so large CIDRs
// cannot indirectly block private addresses.
func IsReservedOrPrivate(prefix netip.Prefix) bool {
	for _, reserved := range reservedPrefixes {
		if prefix.Overlaps(reserved) {
			return true
		}
	}
	return false
}

// IsBlacklisted reports whether an incoming IP matches an enabled entry.
func IsBlacklisted(db *gorm.DB, ipAddress string) bool {
	if db == nil {
		return false
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(ipAddress))
	if err != nil {
		return false
	}
	addr = addr.Unmap()

	var entries []models.IPBlacklist
	if err := db.Where("enabled = ?", true).Find(&entries).Error; err != nil {
		return false
	}
	for _, entry := range entries {
		prefix, err := CandidatePrefix(entry.IPAddress)
		if err != nil {
			continue
		}
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// LocalAddresses returns the host's interface addresses for self-protection
// checks when an administrator tries to block the server itself.
func LocalAddresses() []netip.Addr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := make(map[netip.Addr]struct{})
	var out []netip.Addr
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, raw := range addrs {
			ip, _, err := net.ParseCIDR(raw.String())
			if err != nil {
				continue
			}
			addr, ok := netip.AddrFromSlice(ip)
			if !ok {
				continue
			}
			addr = addr.Unmap()
			if _, exists := seen[addr]; exists {
				continue
			}
			seen[addr] = struct{}{}
			out = append(out, addr)
		}
	}
	return out
}
