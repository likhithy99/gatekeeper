package gate

// Policy holds the in-memory access rules.
type Policy struct {
	allowedTokens map[string]struct{}
}

// NewPolicy returns a Policy pre-loaded with the given tokens.
func NewPolicy(tokens []string) *Policy {
	m := make(map[string]struct{}, len(tokens))
	for _, t := range tokens {
		m[t] = struct{}{}
	}
	return &Policy{allowedTokens: m}
}

// Allow returns true when the token is in the allowed set.
// resource is available for future rule expansion.
func (p *Policy) Allow(token, _ string) bool {
	_, ok := p.allowedTokens[token]
	return ok
}
