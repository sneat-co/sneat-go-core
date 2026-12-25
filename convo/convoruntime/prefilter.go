package convoruntime

import (
	"github.com/sneat-co/sneat-go-core/convospec"
)

// EffectiveScope narrows the catalogs offered to the model for one message,
// using the trigger vocabulary each catalog declared.
//
// It FAILS OPEN by design: narrowing happens only when the declared triggers
// resolve to exactly one catalog. Zero matches (the user said something no
// extension claims, e.g. a bare "milk 2 liters") or matches in two or more
// catalogs (e.g. "buy 2 kg of protein powder", where "buy" is Listus's and "kg"
// is Trackus's) both hand the model the full in-scope set and let it decide.
//
// The consequence of that asymmetry is the point: a prefilter miss costs tokens
// and never changes which action is reachable. Only an over-confident single
// match could misroute, which is why a catalog's triggers must be distinctive
// rather than exhaustive.
//
// The returned value is a scope — a list of catalog IDs — so every downstream
// step (prompt, tool definitions, action lookup) sees one consistent view.
func (r *Runtime) EffectiveScope(scope []string, text string) []string {
	inScope := r.registry.Catalogs(scope)
	if len(inScope) < 2 {
		return scope // nothing to narrow
	}
	normalized := convospec.NormalizeText(text)
	var matched []string
	for _, c := range inScope {
		if c.MatchesTriggers(normalized) {
			matched = append(matched, c.ID)
			if len(matched) > 1 {
				return scope // ambiguous: fail open
			}
		}
	}
	if len(matched) == 1 {
		return matched
	}
	return scope // no trigger matched: fail open
}

// MatchesTriggers reports whether any of the catalog's declared triggers occurs
// in the already-normalized text.
func (c Catalog) MatchesTriggers(normalizedText string) bool {
	return convospec.Catalog{Triggers: c.Triggers}.MatchesTriggers(normalizedText)
}
