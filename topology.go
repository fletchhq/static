package static

import (
	"net/http"
	"slices"
)

// Topology is a Site's split-deploy setup as an export with the given
// options would resolve it, for `topology` and agents. It renders nothing.
type Topology struct {
	Target   string `json:"target"`
	Site     string `json:"site"`
	Backend  string `json:"backend,omitempty"`
	Mode     string `json:"mode"`
	LiveBase string `json:"live_base,omitempty"`
	// Origins are what the backend's fletch.StaticFrontend.Origins must
	// allow.
	Origins     []string        `json:"origins"`
	Credentials bool            `json:"credentials"`
	Dynamic     []string        `json:"dynamic"`
	Proxy       []string        `json:"proxy"`
	Rewrites    []RedirectRule  `json:"rewrites"`
	LiveShells  []TopologyShell `json:"live_shells"`
	Diagnostics []Diagnostic    `json:"diagnostics"`
}

// TopologyShell is one Live route and how it is exported.
type TopologyShell struct {
	Route    string `json:"route,omitempty"`
	Path     string `json:"path"`
	Endpoint string `json:"endpoint"`
	Mode     string `json:"mode"`
}

// Topology resolves the split-deploy setup for o: the mode ("static" with
// no backend, else separate, proxy or mixed), the backend, and the Live
// shells. Configuration problems are in Diagnostics.
func (s *Site) Topology(o ExportOptions) (*Topology, error) {
	e, err := s.newExporter(o)
	if err != nil {
		return nil, err
	}
	if err := e.loadRoutes(); err != nil {
		return nil, err
	}
	e.checkShellNames()
	t := &Topology{Target: e.target.Name(), Site: e.site.String(), Mode: "static", Origins: []string{}, Dynamic: []string{},
		Proxy: []string{}, Rewrites: slices.Clone(e.rewrites), LiveShells: []TopologyShell{}}
	if t.Rewrites == nil {
		t.Rewrites = []RedirectRule{}
	}
	if sp := e.split; sp != nil {
		t.Backend, t.Mode, t.LiveBase, t.Credentials = sp.backendOrigin(), sp.topology, sp.liveBase, sp.credentials
		t.Origins = []string{sp.origin}
		t.Dynamic, t.Proxy = orEmpty(sp.cfg.dynamic), orEmpty(sp.proxy)
		for _, r := range e.routes {
			if r.info.Kind != "live" || r.info.Method != http.MethodGet {
				continue
			}
			t.LiveShells = append(t.LiveShells, TopologyShell{Route: r.info.Name, Path: r.info.Path,
				Endpoint: sp.liveBase + r.info.Path, Mode: sp.shellMode(r).String()})
		}
	}
	t.Diagnostics = e.diags.sorted(o.Allow)
	if t.Diagnostics == nil {
		t.Diagnostics = []Diagnostic{}
	}
	return t, nil
}
