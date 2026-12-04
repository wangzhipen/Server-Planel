package aitools

// routeQueryParam is one URL query parameter a route's handler reads, with
// the value it falls back to when the parameter is left out.
type routeQueryParam struct {
	Name    string
	Default string
}
