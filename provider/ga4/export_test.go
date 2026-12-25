package ga4

// Endpoint returns the URL p posts to, before proxying and without the query.
func Endpoint(p *Provider) string { return p.endpoint }
