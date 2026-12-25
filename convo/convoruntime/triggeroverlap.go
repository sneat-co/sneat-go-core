package convoruntime

import (
	"fmt"
	"sort"
	"strings"
)

// TriggerConflict reports one trigger word claimed by more than one registered
// catalog.
type TriggerConflict struct {
	Trigger  string
	Catalogs []string
}

func (c TriggerConflict) String() string {
	return fmt.Sprintf("trigger %q is claimed by %s", c.Trigger, strings.Join(c.Catalogs, " and "))
}

// TriggerConflicts reports triggers that more than one catalog in scope claims.
//
// An overlap is not an error: two catalogs claiming a word means the prefilter
// sees multiple matches and fails open, which is the safe outcome. What it costs
// is the narrowing — that word can never narrow again — so an overlap is worth
// surfacing as a design smell rather than tolerating silently. A catalog that
// claims a word another already owns has usually reached for something too
// generic.
//
// This is exposed as a queryable rather than enforced at registration precisely
// because it is legal: a host must keep working when two extensions overlap.
func (r *Registry) TriggerConflicts(scope []string) []TriggerConflict {
	owners := make(map[string][]string)
	for _, c := range r.Catalogs(scope) {
		seen := make(map[string]bool, len(c.Triggers))
		for _, trigger := range c.Triggers {
			trigger = strings.TrimSpace(strings.ToLower(trigger))
			if trigger == "" || seen[trigger] {
				continue
			}
			seen[trigger] = true
			owners[trigger] = append(owners[trigger], c.ID)
		}
	}
	var conflicts []TriggerConflict
	for trigger, catalogs := range owners {
		if len(catalogs) < 2 {
			continue
		}
		sort.Strings(catalogs)
		conflicts = append(conflicts, TriggerConflict{Trigger: trigger, Catalogs: catalogs})
	}
	sort.Slice(conflicts, func(i, j int) bool { return conflicts[i].Trigger < conflicts[j].Trigger })
	return conflicts
}

// ShadowedTriggers reports triggers that can never narrow, because a SHORTER
// trigger owned by a different catalog matches every message the longer one
// does.
//
// This is the subtle failure the plain conflict check misses. Listus claiming
// "shopping list" while another catalog claims "list" means every "shopping
// list" message matches both and fails open — so Listus's more specific trigger
// is dead weight, and it looks like it works right up until the other extension
// is registered alongside it.
func (r *Registry) ShadowedTriggers(scope []string) []TriggerConflict {
	type owned struct {
		trigger string
		catalog string
	}
	var all []owned
	for _, c := range r.Catalogs(scope) {
		for _, trigger := range c.Triggers {
			trigger = strings.TrimSpace(strings.ToLower(trigger))
			if trigger != "" {
				all = append(all, owned{trigger: trigger, catalog: c.ID})
			}
		}
	}
	var shadowed []TriggerConflict
	for _, long := range all {
		for _, short := range all {
			if short.catalog == long.catalog || short.trigger == long.trigger {
				continue
			}
			// Does the shorter trigger match every message the longer one does?
			// Word-boundary semantics, so compare on padded word runs.
			if strings.Contains(" "+long.trigger+" ", " "+short.trigger+" ") {
				shadowed = append(shadowed, TriggerConflict{
					Trigger:  long.trigger,
					Catalogs: []string{long.catalog, short.catalog},
				})
			}
		}
	}
	sort.Slice(shadowed, func(i, j int) bool { return shadowed[i].Trigger < shadowed[j].Trigger })
	return shadowed
}
