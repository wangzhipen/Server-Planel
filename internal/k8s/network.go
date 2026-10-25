package k8s

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var (
	emailPattern  = regexp.MustCompile(`^[^@\s]{1,64}@[A-Za-z0-9.-]{1,253}\.[A-Za-z]{2,}$`)
	domainPattern = regexp.MustCompile(`^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
)

// routeMarker is the first line of an nginx site the K8s module wrote; the
// website module shows such sites as coming from K8s.
const routeMarker = "# server-panel-k8s: "

// IngressController is an ingress controller found through its Service.
type IngressController struct {
	Name          string   `json:"name"`
	Namespace     string   `json:"namespace"`
	Class         string   `json:"class"`
	Type          string   `json:"type"`
	HTTPNodePort  int      `json:"httpNodePort,omitempty"`
	HTTPSNodePort int      `json:"httpsNodePort,omitempty"`
	External      []string `json:"external,omitempty"`
}

// Route is a site on the panel's Nginx that forwards to the cluster.
type Route struct {
	Domain    string `json:"domain"`
	Namespace string `json:"namespace"`
	Ingress   string `json:"ingress"`
	Target    string `json:"target"`
	HTTPS     bool   `json:"https"`
	Cert      string `json:"cert,omitempty"` // certificate state from the website module
}

// PanelNginx is the panel-managed Nginx on the cluster's node (agent mode).
type PanelNginx struct {
	HostID    string  `json:"hostId"`
	Installed bool    `json:"installed"`
	Owns80    bool    `json:"owns80"`
	Routes    []Route `json:"routes"`
}

type ExposedPort struct {
	Name     string `json:"name,omitempty"`
	Port     int    `json:"port"`
	NodePort int    `json:"nodePort,omitempty"`
	Protocol string `json:"protocol"`
}

// ExposedService is a NodePort or LoadBalancer service.
type ExposedService struct {
	Namespace string        `json:"namespace"`
	Name      string        `json:"name"`
	Type      string        `json:"type"`
	Ports     []ExposedPort `json:"ports"`
	External  []string      `json:"external,omitempty"`
}

type IssuerStatus struct {
	Name    string `json:"name"`
	Ready   bool   `json:"ready"`
	Message string `json:"message,omitempty"`
}

// NetworkInfo is the network overview and the traffic path the panel
// recommends: A (the cluster's ingress controller owns 80/443), B (the
// panel's Nginx owns them and forwards to the controller's node port) or
// C (there is no ingress controller yet).
type NetworkInfo struct {
	Path         string              `json:"path"`
	Controllers  []IngressController `json:"controllers"`
	Classes      []string            `json:"classes"`
	DefaultClass string              `json:"defaultClass,omitempty"`
	Addons       []AddonStatus       `json:"addons"`
	Issuers      []IssuerStatus      `json:"issuers"`
	Panel        *PanelNginx         `json:"panel,omitempty"`
	Exposed      []ExposedService    `json:"exposed"`
	Nodes        []string            `json:"nodes"`
}

// Network reads the cluster's network overview.
func (s *Service) Network(ctx context.Context, user hosts.User, clusterID string) (NetworkInfo, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return NetworkInfo{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return NetworkInfo{}, err
	}
	as := s.Identity(ctx, user)
	info := NetworkInfo{Controllers: []IngressController{}, Classes: []string{}, Addons: []AddonStatus{}, Issuers: []IssuerStatus{}, Exposed: []ExposedService{}, Nodes: []string{}}
	// Project members may not list services cluster-wide; they still get
	// the rest of the overview.
	var services, all, classes, issuers list
	var allErr, classesErr, issuersErr error
	addons := make([]AddonStatus, len(Addons))
	fetches := []func(){
		func() {
			_ = client.Do(ctx, Request{Path: "/api/v1/services", Query: url.Values{"limit": {"1000"}}, As: as}, &services)
		},
		func() {
			classesErr = client.Do(ctx, Request{Path: "/apis/networking.k8s.io/v1/ingressclasses", As: as}, &classes)
		},
		func() {
			issuersErr = client.Do(ctx, Request{Path: "/apis/cert-manager.io/v1/clusterissuers", As: as}, &issuers)
		},
		func() { info.Nodes = nodeAddresses(ctx, client, as) },
	}
	if user.Role == RoleMember {
		// Ingress controllers run outside a member's projects; finding them
		// (as the panel) only reports which controller and node ports exist.
		fetches = append(fetches, func() {
			allErr = client.Do(ctx, Request{Path: "/api/v1/services", Query: url.Values{"limit": {"1000"}}}, &all)
		})
	}
	for index, addon := range Addons {
		fetches = append(fetches, func() { addons[index] = s.addonStatus(ctx, client, clusterID, addon) })
	}
	if cluster.Mode == "agent" && cluster.HostID != "" && s.Exec != nil && user.Role == RoleAdmin {
		fetches = append(fetches, func() { info.Panel = s.panelNginx(ctx, user, cluster) })
	}
	concurrently(fetches...)
	info.Controllers = controllersOf(services.Items)
	if user.Role == RoleMember && allErr == nil {
		info.Controllers = controllersOf(all.Items)
	}
	for _, item := range services.Items {
		kind := str(item, "spec", "type")
		if kind != "NodePort" && kind != "LoadBalancer" {
			continue
		}
		exposed := ExposedService{Namespace: str(item, "metadata", "namespace"), Name: str(item, "metadata", "name"), Type: kind, Ports: []ExposedPort{}, External: lbAddresses(item)}
		for _, entry := range anyList(dig(item, "spec", "ports")) {
			port, _ := entry.(map[string]any)
			exposed.Ports = append(exposed.Ports, ExposedPort{Name: str(port, "name"), Port: intOf(port["port"], 0), NodePort: intOf(port["nodePort"], 0), Protocol: nonEmpty(str(port, "protocol"), "TCP")})
		}
		info.Exposed = append(info.Exposed, exposed)
	}
	if classesErr == nil {
		for _, item := range classes.Items {
			name := str(item, "metadata", "name")
			info.Classes = append(info.Classes, name)
			if str(item, "metadata", "annotations", "ingressclass.kubernetes.io/is-default-class") == "true" {
				info.DefaultClass = name
			}
		}
	}
	info.Addons = append(info.Addons, addons...)
	if issuersErr == nil {
		for _, item := range issuers.Items {
			issuer := IssuerStatus{Name: str(item, "metadata", "name")}
			for _, entry := range anyList(dig(item, "status", "conditions")) {
				condition, _ := entry.(map[string]any)
				if str(condition, "type") == "Ready" {
					issuer.Ready, issuer.Message = str(condition, "status") == "True", str(condition, "message")
				}
			}
			info.Issuers = append(info.Issuers, issuer)
		}
	}
	switch {
	case info.Panel != nil && info.Panel.Owns80:
		info.Path = "B"
	case len(info.Controllers) > 0:
		info.Path = "A"
	default:
		info.Path = "C"
	}
	return info, nil
}

func controllersOf(services []map[string]any) []IngressController {
	out := []IngressController{}
	for _, item := range services {
		name := str(item, "metadata", "name")
		app := str(item, "metadata", "labels", "app.kubernetes.io/name")
		component := str(item, "metadata", "labels", "app.kubernetes.io/component")
		class := ""
		switch {
		case app == "traefik" || name == "traefik":
			class = "traefik"
		case (app == "ingress-nginx" && component == "controller" || name == "ingress-nginx-controller") && !strings.Contains(name, "admission"):
			class = "nginx"
		default:
			continue
		}
		controller := IngressController{Name: name, Namespace: str(item, "metadata", "namespace"), Class: class, Type: str(item, "spec", "type"), External: lbAddresses(item)}
		for _, entry := range anyList(dig(item, "spec", "ports")) {
			port, _ := entry.(map[string]any)
			portName, number, nodePort := str(port, "name"), intOf(port["port"], 0), intOf(port["nodePort"], 0)
			switch {
			case number == 80 || portName == "web" || portName == "http":
				controller.HTTPNodePort = nodePort
			case number == 443 || portName == "websecure" || portName == "https":
				controller.HTTPSNodePort = nodePort
			}
		}
		out = append(out, controller)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Class < out[j].Class })
	return out
}

func lbAddresses(service map[string]any) []string {
	var out []string
	for _, entry := range anyList(dig(service, "status", "loadBalancer", "ingress")) {
		ingress, _ := entry.(map[string]any)
		if address := nonEmpty(str(ingress, "ip"), str(ingress, "hostname")); address != "" {
			out = append(out, address)
		}
	}
	return out
}

func nodeAddresses(ctx context.Context, client *Client, as *Identity) []string {
	out := []string{}
	var nodes list
	if client.Do(ctx, Request{Path: "/api/v1/nodes", As: as}, &nodes) != nil {
		return out
	}
	for _, node := range nodes.Items {
		for _, entry := range anyList(dig(node, "status", "addresses")) {
			address, _ := entry.(map[string]any)
			if kind := str(address, "type"); kind == "InternalIP" || kind == "ExternalIP" {
				out = append(out, str(address, "address"))
			}
		}
	}
	return out
}

const panelNginxScript = `if command -v nginx >/dev/null 2>&1; then echo "nginx installed"; fi
if { ss -ltnp 2>/dev/null || netstat -ltnp 2>/dev/null; } | grep -E '[:.]80 ' | grep -q nginx; then echo "nginx owns80"; fi
for f in /etc/nginx/conf.d/server-panel-*.conf; do
  [ -f "$f" ] || continue
  m=$(sed -n 's/^# server-panel-k8s: *//p' "$f" | head -n 1)
  [ -n "$m" ] || continue
  d=$(sed -n 's/^[[:space:]]*server_name[[:space:]][[:space:]]*\([^;]*\);.*/\1/p' "$f" | head -n 1)
  t=$(sed -n 's/.*proxy_pass[[:space:]][[:space:]]*\([^;]*\);.*/\1/p' "$f" | head -n 1)
  slug=${f##*/server-panel-}; slug=${slug%.conf}; ssl=0
  [ -f "/etc/nginx/server-panel.d/$slug/ssl.conf" ] && ssl=1
  echo "route $d $ssl $t $m"
done`

func (s *Service) panelNginx(ctx context.Context, user hosts.User, cluster Cluster) *PanelNginx {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result, err := s.Exec.Run(ctx, user, cluster.HostID, panelNginxScript, 25*time.Second)
	if err != nil {
		return nil
	}
	panel := &PanelNginx{HostID: cluster.HostID, Routes: []Route{}}
	certs := map[string]string{}
	if s.CertStates != nil {
		certs = s.CertStates(ctx, cluster.HostID)
	}
	for _, line := range strings.Split(result.Output, "\n") {
		fields := strings.Fields(line)
		switch {
		case len(fields) == 2 && fields[0] == "nginx" && fields[1] == "installed":
			panel.Installed = true
		case len(fields) == 2 && fields[0] == "nginx" && fields[1] == "owns80":
			panel.Owns80 = true
		case len(fields) == 6 && fields[0] == "route" && fields[4] == cluster.ID:
			namespace, ingress, _ := strings.Cut(fields[5], "/")
			panel.Routes = append(panel.Routes, Route{Domain: fields[1], HTTPS: fields[2] == "1", Target: fields[3], Namespace: namespace, Ingress: ingress, Cert: certs[fields[1]]})
		}
	}
	return panel
}

// RouteInput publishes an Ingress host through the panel's Nginx (path B).
type RouteInput struct {
	Domain     string `json:"domain"`
	Namespace  string `json:"namespace"`
	Ingress    string `json:"ingress"`
	HTTPS      bool   `json:"https"`
	ForceHTTPS bool   `json:"forceHttps"`
}

// PublishRoute writes the panel Nginx site that forwards a domain to the
// ingress controller's node port, then (optionally) requests its HTTPS
// certificate through the website module, whose HTTP-01 validation passes
// through the same Nginx.
func (s *Service) PublishRoute(ctx context.Context, user hosts.User, clusterID string, input RouteInput) (Route, error) {
	if user.Role != RoleAdmin {
		return Route{}, fmt.Errorf("%w: only administrators can change the panel's Nginx", ErrDenied)
	}
	input.Domain = strings.ToLower(strings.TrimSpace(input.Domain))
	if !domainPattern.MatchString(input.Domain) || !segment.MatchString(input.Namespace) || !segment.MatchString(input.Ingress) {
		return Route{}, ErrInvalid
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Route{}, err
	}
	if cluster.Mode != "agent" || cluster.HostID == "" || s.Exec == nil {
		return Route{}, fmt.Errorf("%w: forwarding through the panel's Nginx needs a cluster connected through its node's Agent", ErrInvalid)
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return Route{}, err
	}
	as := s.Identity(ctx, user)
	ingresses, _ := LookupResource("ingresses")
	var ingress map[string]any
	if err := client.Do(ctx, Request{Path: ingresses.Path(input.Namespace, input.Ingress), As: as}, &ingress); err != nil {
		return Route{}, translate(err)
	}
	found := false
	for _, entry := range anyList(dig(ingress, "spec", "rules")) {
		rule, _ := entry.(map[string]any)
		if strings.EqualFold(str(rule, "host"), input.Domain) {
			found = true
		}
	}
	if !found {
		return Route{}, fmt.Errorf("%w: the Ingress has no rule for %s", ErrInvalid, input.Domain)
	}
	class := nonEmpty(str(ingress, "spec", "ingressClassName"), str(ingress, "metadata", "annotations", "kubernetes.io/ingress.class"))
	if class == "" {
		class = defaultIngressClass(ctx, client, as)
	}
	var services list
	if err := client.Do(ctx, Request{Path: "/api/v1/services", Query: url.Values{"limit": {"1000"}}, As: as}, &services); err != nil {
		return Route{}, translate(err)
	}
	nodePort := 0
	for _, controller := range controllersOf(services.Items) {
		if (controller.Class == class || class == "") && controller.HTTPNodePort > 0 {
			nodePort = controller.HTTPNodePort
			break
		}
	}
	if nodePort == 0 {
		return Route{}, fmt.Errorf("%w: no ingress controller with a node port serves the class %q", ErrInvalid, class)
	}
	// The node addresses come from the cluster: only literal IPs reach the
	// script.
	var addresses []string
	for _, address := range nodeAddresses(ctx, client, as) {
		if parsed, err := netip.ParseAddr(address); err == nil && parsed.Is4() {
			addresses = append(addresses, parsed.String())
		}
	}
	candidates := strings.Join(append(addresses, "127.0.0.1"), " ")
	marker := routeMarker + cluster.ID + " " + input.Namespace + "/" + input.Ingress
	content := marker + "\nserver {\n    listen 80;\n    server_name " + input.Domain + ";\n    include /etc/nginx/server-panel.d/" + siteSlug(input.Domain) + "/*.conf;\n" +
		"    client_max_body_size 64m;\n" +
		"    location / {\n        proxy_pass http://__TARGET__:" + strconv.Itoa(nodePort) + ";\n        proxy_http_version 1.1;\n        proxy_set_header Host $host;\n        proxy_set_header X-Real-IP $remote_addr;\n        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n        proxy_set_header X-Forwarded-Proto $scheme;\n        proxy_set_header Upgrade $http_upgrade;\n        proxy_set_header Connection $http_connection;\n        proxy_read_timeout 300s;\n    }\n}\n"
	script := publishScript(input.Domain, cluster.ID, candidates, content)
	result, err := s.Exec.Run(ctx, user, cluster.HostID, script, 60*time.Second)
	outcome := "success"
	if err != nil || !strings.Contains(result.Output, "__PUBLISHED__") {
		outcome = "failed"
	}
	s.audit(ctx, user, "k8s.route.publish", cluster, outcome, input.Domain+" -> "+input.Namespace+"/"+input.Ingress)
	if err != nil {
		return Route{}, err
	}
	if outcome == "failed" {
		return Route{}, fmt.Errorf("%w: %s", ErrInvalid, lastLines(result.Output, 3))
	}
	route := Route{Domain: input.Domain, Namespace: input.Namespace, Ingress: input.Ingress, Target: strings.TrimSpace(afterLine(result.Output, "target "))}
	if input.HTTPS && s.RequestCert != nil {
		if err := s.RequestCert(ctx, user, cluster.HostID, input.Domain, input.ForceHTTPS); err != nil {
			return route, fmt.Errorf("the site is published over HTTP, but the certificate request failed: %w", err)
		}
		route.Cert = "issuing"
	}
	return route, nil
}

func siteSlug(domain string) string { return strings.ReplaceAll(domain, ".", "-") }

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }

func publishScript(domain, clusterID, candidates, content string) string {
	slug := siteSlug(domain)
	return `set -eu
f=/etc/nginx/conf.d/server-panel-` + slug + `.conf
command -v nginx >/dev/null 2>&1 || { echo "nginx is not installed on this node" >&2; exit 3; }
if [ -e "$f.disabled" ]; then echo "the website module has a disabled site ` + domain + `" >&2; exit 4; fi
if [ -e "$f" ] && ! grep -q ` + shellQuote("^"+routeMarker+clusterID+" ") + ` "$f"; then echo "the site ` + domain + ` already exists in the website module" >&2; exit 4; fi
target=127.0.0.1
for ip in ` + candidates + `; do
  if ip -o addr 2>/dev/null | grep -q " $ip/"; then target=$ip; break; fi
done
b=$(mktemp /tmp/sp-k8s-route.XXXXXX); had=0
if [ -e "$f" ]; then cp -p "$f" "$b"; had=1; fi
mkdir -p /etc/nginx/server-panel.d/` + slug + `
umask 022
echo ` + shellQuote(base64.StdEncoding.EncodeToString([]byte(content))) + ` | base64 -d | sed "s/__TARGET__/$target/" > "$f"
if ! nginx -t >/dev/null 2>&1 || ! { systemctl reload nginx 2>/dev/null || nginx -s reload; }; then
  nginx -t 2>&1 | tail -n 3 >&2 || true
  if [ "$had" = 1 ]; then cp -p "$b" "$f"; else rm -f "$f"; fi
  rm -f "$b"; nginx -t >/dev/null 2>&1 && { systemctl reload nginx 2>/dev/null || nginx -s reload; } || true
  exit 5
fi
rm -f "$b"
echo "target $target"
echo __PUBLISHED__`
}

// UnpublishRoute removes a site this cluster published (and its
// certificate record in the website module).
func (s *Service) UnpublishRoute(ctx context.Context, user hosts.User, clusterID, domain string) error {
	if user.Role != RoleAdmin {
		return ErrDenied
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	if !domainPattern.MatchString(domain) {
		return ErrInvalid
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return err
	}
	if cluster.Mode != "agent" || cluster.HostID == "" || s.Exec == nil {
		return ErrInvalid
	}
	if s.RemoveCert != nil {
		_ = s.RemoveCert(ctx, user, cluster.HostID, domain)
	}
	slug := siteSlug(domain)
	script := `set -eu
f=/etc/nginx/conf.d/server-panel-` + slug + `.conf
[ -e "$f" ] || { echo __REMOVED__; exit 0; }
grep -q ` + shellQuote("^"+routeMarker+cluster.ID+" ") + ` "$f" || { echo "the site ` + domain + ` was not published by this cluster" >&2; exit 4; }
b=$(mktemp /tmp/sp-k8s-route.XXXXXX); cp -p "$f" "$b"; rm -f "$f"
if ! nginx -t >/dev/null 2>&1 || ! { systemctl reload nginx 2>/dev/null || nginx -s reload; }; then cp -p "$b" "$f"; rm -f "$b"; exit 5; fi
rm -f "$b"; rm -rf /etc/nginx/server-panel.d/` + slug + `
echo __REMOVED__`
	result, err := s.Exec.Run(ctx, user, cluster.HostID, script, 60*time.Second)
	outcome := "success"
	if err != nil || !strings.Contains(result.Output, "__REMOVED__") {
		outcome = "failed"
	}
	s.audit(ctx, user, "k8s.route.unpublish", cluster, outcome, domain)
	if err != nil {
		return err
	}
	if outcome == "failed" {
		return fmt.Errorf("%w: %s", ErrInvalid, lastLines(result.Output, 3))
	}
	return nil
}

func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "; ")
}

func afterLine(text, prefix string) string {
	for _, line := range strings.Split(text, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
			return rest
		}
	}
	return ""
}
