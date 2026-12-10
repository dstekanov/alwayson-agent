package config

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

// Exact Lab 04 Pod stdio commands. Accepted only when --lab04-pod-mcp is set.
var (
	lab04K8sCommand = []string{
		"/usr/local/bin/kubernetes-mcp-server",
		"--config",
		"/etc/alwayson/k8s-mcp.toml",
	}
	lab04GitHubCommand = []string{
		"/usr/local/bin/github-mcp-server",
		"stdio",
		"--read-only",
		"--tools=get_file_contents,get_latest_release,list_releases",
	}
)

// MCPServer is one --mcp-server value after validation.
// Command is set for the stdio form and has exactly two fields:
// the binary path and the fixed argument mcp-stdio.
type MCPServer struct {
	Name    string
	URL     string
	Command []string
}

// MCPToolAllow is one --mcp-allow-tools value. Tools are exact names or path.Match patterns.
type MCPToolAllow struct {
	Server string
	Tools  []string
}

// TrustedEndpoint is one exact HTTPS URL the process may dial for a named server.
type TrustedEndpoint struct {
	Name string
	URL  string
}

// MCPHeader is one --mcp-header value after validation.
// Value is kept for the HTTP client and is not part of flag or log text.
type MCPHeader struct {
	Server string
	Key    string
	Value  string
}

// stringList is a repeatable flag. Set accepts the raw text so the flag
// package does not echo it back in an error. Validate parses it.
type stringList []string

func (l *stringList) String() string {
	if l == nil || len(*l) == 0 {
		return ""
	}
	return fmt.Sprintf("%d value(s)", len(*l))
}

func (l *stringList) Set(v string) error {
	*l = append(*l, v)
	return nil
}

// HeaderValues returns the values stored for one server and header key.
func (c Config) HeaderValues(server, key string) []string {
	var out []string
	for _, h := range c.MCPHeaders {
		if h.Server == server && strings.EqualFold(h.Key, key) {
			out = append(out, h.Value)
		}
	}
	return out
}

func (c *Config) validateMCP() error {
	servers, err := parseServers(c.serverArgs, c.Lab04PodMCP)
	if err != nil {
		return err
	}
	headers, err := parseHeaders(c.headerArgs, servers)
	if err != nil {
		return err
	}
	allow, err := parseAllow(c.allowArgs, servers)
	if err != nil {
		return err
	}
	owners, err := parseOwners(c.ownerArgs)
	if err != nil {
		return err
	}
	if err := requireGitHubOwners(servers, owners); err != nil {
		return err
	}
	trusted, err := parseTrusted(c.trustedArgs)
	if err != nil {
		return err
	}
	if err := requireTrusted(servers, trusted); err != nil {
		return err
	}
	if err := validateListen(c.MCPListen); err != nil {
		return err
	}
	c.MCPServers = servers
	c.MCPHeaders = headers
	c.MCPAllow = allow
	c.GitHubOwners = owners
	c.TrustedHTTPS = trusted
	return nil
}

// AllowMap returns --mcp-allow-tools patterns keyed by lower-case server name.
func (c Config) AllowMap() map[string][]string {
	if len(c.MCPAllow) == 0 {
		return nil
	}
	out := make(map[string][]string, len(c.MCPAllow))
	for _, item := range c.MCPAllow {
		out[strings.ToLower(item.Server)] = append([]string(nil), item.Tools...)
	}
	return out
}

func parseServers(raw []string, lab04 bool) ([]MCPServer, error) {
	seen := map[string]bool{}
	out := make([]MCPServer, 0, len(raw))
	for _, item := range raw {
		server, err := parseMCPServer(item, lab04)
		if err != nil {
			return nil, err
		}
		if seen[server.Name] {
			return nil, fmt.Errorf("duplicate --mcp-server name %q", server.Name)
		}
		seen[server.Name] = true
		out = append(out, server)
	}
	return out, nil
}

func parseMCPServer(s string, lab04 bool) (MCPServer, error) {
	s = strings.TrimSpace(s)
	name, rest, ok := strings.Cut(s, "=")
	name = strings.TrimSpace(name)
	rest = strings.TrimSpace(rest)
	if !ok || name == "" || rest == "" || !safeName(name) {
		return MCPServer{}, fmt.Errorf("invalid --mcp-server (want name=http://127.0.0.1:port[/path] or name=cmd:<binary> mcp-stdio)")
	}
	if strings.HasPrefix(rest, "cmd:") {
		fields := strings.Fields(strings.TrimPrefix(rest, "cmd:"))
		// With --lab04-pod-mcp, k8s and github accept only the exact Pod commands.
		// Legacy mcp-stdio under those names is rejected so it cannot bypass the allowlist.
		if lab04 && (name == "k8s" || name == "github") {
			if cmd, ok := matchLab04StdioCommand(name, fields); ok {
				return MCPServer{Name: name, Command: cmd}, nil
			}
			return MCPServer{}, fmt.Errorf("invalid --mcp-server stdio command (want name=cmd:<binary> mcp-stdio)")
		}
		if isSelfStdioCommand(fields) {
			return MCPServer{Name: name, Command: fields}, nil
		}
		if lab04 {
			if cmd, ok := matchLab04StdioCommand(name, fields); ok {
				return MCPServer{Name: name, Command: cmd}, nil
			}
		}
		return MCPServer{}, fmt.Errorf("invalid --mcp-server stdio command (want name=cmd:<binary> mcp-stdio)")
	}
	u, err := url.Parse(rest)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return MCPServer{}, fmt.Errorf("invalid --mcp-server URL (want http://127.0.0.1:port/mcp or http://[::1]:port/mcp)")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return MCPServer{}, fmt.Errorf("invalid --mcp-server URL scheme (want http or https)")
	}
	if !literalLoopback(u.Hostname()) {
		if u.Scheme != "https" || u.Port() == "" {
			return MCPServer{}, fmt.Errorf("invalid --mcp-server URL host (want 127.0.0.1 or ::1, or https with an explicit port listed in --mcp-trusted-https)")
		}
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/mcp"
	}
	u.RawPath = ""
	return MCPServer{Name: name, URL: u.String()}, nil
}

func parseTrusted(raw []string) ([]TrustedEndpoint, error) {
	seen := map[string]bool{}
	var out []TrustedEndpoint
	for _, item := range raw {
		name, rest, ok := strings.Cut(strings.TrimSpace(item), "=")
		name = strings.TrimSpace(name)
		rest = strings.TrimSpace(rest)
		if !ok || !safeName(name) || rest == "" {
			return nil, fmt.Errorf("invalid --mcp-trusted-https (want name=https://host:port/path)")
		}
		u, err := url.Parse(rest)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.Port() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path == "" || u.Path == "/" {
			return nil, fmt.Errorf("invalid --mcp-trusted-https URL (want https://host:port/path)")
		}
		if literalLoopback(u.Hostname()) {
			return nil, fmt.Errorf("invalid --mcp-trusted-https host (loopback does not use this flag)")
		}
		if strings.ContainsAny(u.Hostname(), "*?") || strings.Contains(u.Path, "*") {
			return nil, fmt.Errorf("invalid --mcp-trusted-https (wildcards are not allowed)")
		}
		u.RawPath = ""
		if seen[name] {
			return nil, fmt.Errorf("duplicate --mcp-trusted-https name %q", name)
		}
		seen[name] = true
		out = append(out, TrustedEndpoint{Name: name, URL: u.String()})
	}
	return out, nil
}

func requireTrusted(servers []MCPServer, trusted []TrustedEndpoint) error {
	byName := map[string]string{}
	for _, item := range trusted {
		byName[item.Name] = item.URL
	}
	for _, server := range servers {
		if server.URL == "" {
			continue
		}
		u, err := url.Parse(server.URL)
		if err != nil {
			return err
		}
		if literalLoopback(u.Hostname()) {
			if _, ok := byName[server.Name]; ok {
				return fmt.Errorf("invalid --mcp-trusted-https %q (that server is loopback)", server.Name)
			}
			continue
		}
		want, ok := byName[server.Name]
		if !ok || want != server.URL {
			return fmt.Errorf("invalid --mcp-server %q (non-loopback https requires the same URL in --mcp-trusted-https)", server.Name)
		}
	}
	for _, item := range trusted {
		found := false
		for _, server := range servers {
			if server.Name == item.Name && server.URL == item.URL {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("invalid --mcp-trusted-https %q (no matching --mcp-server)", item.Name)
		}
	}
	return nil
}

// TokenEnvName is MCP_<NAME>_TOKEN. The value is read by the process and is not a flag.
func TokenEnvName(server string) string {
	var b strings.Builder
	b.WriteString("MCP_")
	for _, r := range strings.ToUpper(server) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	b.WriteString("_TOKEN")
	return b.String()
}

func parseAllow(raw []string, servers []MCPServer) ([]MCPToolAllow, error) {
	known := map[string]bool{}
	for _, server := range servers {
		known[strings.ToLower(server.Name)] = true
	}
	seen := map[string]bool{}
	out := make([]MCPToolAllow, 0, len(raw))
	for _, item := range raw {
		server, tools, err := parseAllowItem(item)
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(server)
		if !known[key] {
			return nil, fmt.Errorf("invalid --mcp-allow-tools server %q (not a configured --mcp-server)", server)
		}
		if seen[key] {
			return nil, fmt.Errorf("duplicate --mcp-allow-tools server %q", server)
		}
		seen[key] = true
		out = append(out, MCPToolAllow{Server: server, Tools: tools})
	}
	return out, nil
}

func parseAllowItem(s string) (string, []string, error) {
	s = strings.TrimSpace(s)
	server, list, ok := strings.Cut(s, "=")
	server = strings.TrimSpace(server)
	if !ok || !safeName(server) || strings.TrimSpace(list) == "" {
		return "", nil, fmt.Errorf("invalid --mcp-allow-tools (want server=tool,tool)")
	}
	var tools []string
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if !safeToolPattern(part) {
			return "", nil, fmt.Errorf("invalid --mcp-allow-tools pattern %q", part)
		}
		tools = append(tools, part)
	}
	if len(tools) == 0 {
		return "", nil, fmt.Errorf("invalid --mcp-allow-tools (want server=tool,tool)")
	}
	return server, tools, nil
}

func parseOwners(raw []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if !safeOwner(item) {
			return nil, fmt.Errorf("invalid --mcp-github-owner %q", item)
		}
		key := strings.ToLower(item)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, item)
	}
	return out, nil
}

func requireGitHubOwners(servers []MCPServer, owners []string) error {
	for _, server := range servers {
		switch strings.ToLower(server.Name) {
		case "github", "gh":
			if len(owners) == 0 {
				return fmt.Errorf("invalid --mcp-server %q (a github server requires --mcp-github-owner)", server.Name)
			}
		}
	}
	return nil
}

func safeToolPattern(pattern string) bool {
	if pattern == "" || pattern == "*" || len(pattern) > 128 {
		return false
	}
	if strings.ContainsAny(pattern, " \t\r\n/\\$`;|&<>") {
		return false
	}
	return true
}

func safeOwner(owner string) bool {
	if owner == "" || len(owner) > 128 || strings.Contains(owner, "..") {
		return false
	}
	parts := strings.Split(owner, "/")
	if len(parts) > 2 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, r := range part {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
				continue
			}
			return false
		}
	}
	return true
}

func parseHeaders(raw []string, servers []MCPServer) ([]MCPHeader, error) {
	known := map[string]bool{}
	for _, server := range servers {
		known[server.Name] = true
	}
	out := make([]MCPHeader, 0, len(raw))
	for _, item := range raw {
		header, err := parseMCPHeader(item)
		if err != nil {
			return nil, err
		}
		if !known[header.Server] {
			return nil, fmt.Errorf("invalid --mcp-header server %q (not a configured --mcp-server)", header.Server)
		}
		out = append(out, header)
	}
	return out, nil
}

func parseMCPHeader(s string) (MCPHeader, error) {
	s = strings.TrimSpace(s)
	server, rest, ok := strings.Cut(s, ":")
	server = strings.TrimSpace(server)
	key, value, ok2 := strings.Cut(rest, "=")
	key = strings.TrimSpace(key)
	if !ok || !ok2 || !safeName(server) || key == "" || strings.ContainsAny(key, " \t\r\n") {
		return MCPHeader{}, fmt.Errorf("invalid --mcp-header (want name:Key=Value)")
	}
	if credentialHeader(key) {
		return MCPHeader{}, fmt.Errorf("invalid --mcp-header key %q (credential headers are not accepted on the command line)", key)
	}
	return MCPHeader{Server: server, Key: key, Value: value}, nil
}

func validateListen(addr string) error {
	if addr == "" {
		return nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !literalLoopback(host) {
		return fmt.Errorf("invalid --mcp-listen (want 127.0.0.1:port or [::1]:port)")
	}
	n, err := parsePort(port)
	if err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("invalid --mcp-listen port (want 0 through 65535)")
	}
	return nil
}

func parsePort(port string) (int, error) {
	n := 0
	if port == "" {
		return 0, fmt.Errorf("empty port")
	}
	for _, r := range port {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("bad port")
		}
		n = n*10 + int(r-'0')
		if n > 65535 {
			return 0, fmt.Errorf("bad port")
		}
	}
	return n, nil
}

func safeName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func safeCommandPath(path string) bool {
	if path == "" || strings.ContainsAny(path, "\x00\r\n$`;|&<>") {
		return false
	}
	return true
}

func isSelfStdioCommand(fields []string) bool {
	return len(fields) == 2 && fields[1] == "mcp-stdio" && safeCommandPath(fields[0])
}

func matchLab04StdioCommand(name string, fields []string) ([]string, bool) {
	var want []string
	switch name {
	case "k8s":
		want = lab04K8sCommand
	case "github":
		want = lab04GitHubCommand
	default:
		return nil, false
	}
	if !slices.Equal(fields, want) {
		return nil, false
	}
	return append([]string(nil), fields...), true
}

// Lab04K8sCommand returns the exact approved kubernetes stdio argv when --lab04-pod-mcp is on.
func Lab04K8sCommand() []string {
	return append([]string(nil), lab04K8sCommand...)
}

// Lab04GitHubCommand returns the exact approved github stdio argv when --lab04-pod-mcp is on.
func Lab04GitHubCommand() []string {
	return append([]string(nil), lab04GitHubCommand...)
}

func credentialHeader(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	switch k {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return true
	}
	return strings.Contains(k, "token") ||
		strings.Contains(k, "secret") ||
		strings.Contains(k, "password") ||
		strings.Contains(k, "api-key") ||
		strings.Contains(k, "apikey")
}

func literalLoopback(host string) bool {
	host = strings.Trim(host, "[]")
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() && !ip.IsUnspecified()
}
