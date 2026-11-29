package main

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// dbAddr is every place one database value can send a client. It fails closed:
// a value kitt cannot read is a Problem, never "no host".
type dbAddr struct {
	// Hosts are all the hosts the value names: the authority's (a list for
	// several) and a query's host= or hostaddr=, which libpq prefers over it.
	Hosts []string
	// Problem says why the value cannot be shown to stay on this machine.
	Problem string
}

// parseDBAddr reads a database value. A value with no scheme is a bare host
// for a host variable and no address otherwise.
func parseDBAddr(key, value string) dbAddr {
	value = strings.TrimSpace(value)
	if hostKey(key) && bareHost.MatchString(value) {
		host, _, _ := strings.Cut(value, ":")
		return dbAddr{Hosts: []string{host}}
	}
	scheme := schemeOf(value)
	if scheme == "" {
		return dbAddr{}
	}
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "file:") || strings.HasPrefix(lower, "sqlite:") {
		return dbAddr{}
	}
	rest := value[len(scheme)+3:]
	authority, tail := rest, ""
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority, tail = rest[:i], rest[i:]
	}
	userinfo := ""
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		userinfo, authority = authority[:at+1], authority[at+1:]
	}
	var addr dbAddr
	hosts := strings.Split(authority, ",")
	for _, h := range hosts {
		host, ok := hostOfAuthority(h)
		if !ok {
			return dbAddr{Problem: "its host list cannot be read"}
		}
		if host != "" {
			addr.Hosts = append(addr.Hosts, host)
		}
	}
	// One host only is handed to the URL parser, which reads the rest (the password, the query).
	u, err := url.Parse(value[:len(scheme)+3] + userinfo + hosts[0] + tail)
	if err != nil {
		return dbAddr{Problem: "the value cannot be parsed"}
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return dbAddr{Problem: "its query cannot be parsed"}
	}
	for name, values := range query {
		switch strings.ToLower(name) {
		case "service", "servicefile":
			return dbAddr{Problem: "it names a connection service, which can point anywhere"}
		case "host", "hostaddr":
			for _, v := range values {
				for _, h := range strings.Split(v, ",") {
					if h = strings.TrimSpace(h); h != "" && !strings.HasPrefix(h, "/") {
						addr.Hosts = append(addr.Hosts, h)
					}
				}
			}
		}
	}
	return addr
}

// hostOfAuthority is the host of one "host:port" or "[v6]:port" entry.
func hostOfAuthority(entry string) (string, bool) {
	if entry == "" {
		return "", true
	}
	u, err := url.Parse("x://" + entry)
	if err != nil {
		return "", false
	}
	return u.Hostname(), true
}

// offence is the first thing that makes the address not local: the host that is
// not, or the reason it cannot be read. "" means every host it names is local.
func (a dbAddr) offence(local []string) string {
	if a.Problem != "" {
		return "not understood (" + a.Problem + "), treated as not local"
	}
	for _, h := range a.Hosts {
		if !isLocalHost(h, local) {
			return h
		}
	}
	return ""
}

// nonLocalTargets lists, one line each, every address in the database's own output
// that is not positively local. A reset or a seed needs it empty: an error, a missing
// address or an unreadable value never counts as local.
func nonLocalTargets(local []string, env map[string]string) []string {
	var out []string
	seen := false
	for _, key := range sortedKeys(env) {
		value := env[key]
		if !strings.Contains(value, "://") && !(dbKey.MatchString(key) && parseDBAddr(key, value).Hosts != nil) {
			continue
		}
		seen = true
		addr := parseDBAddr(key, value)
		if addr.Problem == "" && len(addr.Hosts) == 0 {
			continue
		}
		if why := addr.offence(local); why != "" {
			target := why
			if addr.Problem == "" {
				target = describeHostname(why, "")
				if why == addr.Hosts[0] {
					if d := describeDB(value); d != "" {
						target = d
					}
				}
			}
			out = append(out, fmt.Sprintf("  %s  ->  %s", key, target))
		}
	}
	if !seen {
		out = append(out, "  the database reports no address, so kitt cannot tell it is local")
	}
	sort.Strings(out)
	return out
}
