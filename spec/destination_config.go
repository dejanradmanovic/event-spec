package spec

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// configRule is what a provider's config must set, from the destination JSON Schema: every
// key in required, and exactly one of each group in oneOf.
type configRule struct {
	required []string
	oneOf    [][]string
}

// providerConfigRules are the rules of the providers the destination schema describes, read
// from it so the schema and validate agree.
var providerConfigRules = sync.OnceValue(func() map[string]configRule {
	data, _ := JSONSchema("destination")
	var s struct {
		AllOf []struct {
			If struct {
				Properties struct {
					Provider struct {
						Const string `json:"const"`
					} `json:"provider"`
				} `json:"properties"`
			} `json:"if"`
			Then struct {
				Properties struct {
					Config struct {
						Required []string `json:"required"`
						OneOf    []struct {
							Required []string `json:"required"`
						} `json:"oneOf"`
					} `json:"config"`
				} `json:"properties"`
			} `json:"then"`
		} `json:"allOf"`
	}
	rules := map[string]configRule{}
	if json.Unmarshal(data, &s) != nil {
		return rules
	}
	for _, branch := range s.AllOf {
		provider := branch.If.Properties.Provider.Const
		if provider == "" {
			continue
		}
		cfg := branch.Then.Properties.Config
		r := configRule{required: cfg.Required}
		for _, alt := range cfg.OneOf {
			r.oneOf = append(r.oneOf, alt.Required)
		}
		rules[provider] = r
	}
	return rules
})

// checkProviderConfig reports what a destination's config is missing for its provider. A
// "${VAR}" reference counts as set; an empty value doesn't.
func checkProviderConfig(def *DestinationDef, add func(field, msg string)) {
	rule, ok := providerConfigRules()[def.Provider]
	if !ok {
		return
	}
	set := func(key string) bool {
		v, ok := def.Config[key]
		if !ok || v == nil {
			return false
		}
		if s, isString := v.(string); isString {
			return strings.TrimSpace(s) != ""
		}
		return true
	}
	for _, key := range rule.required {
		if !set(key) {
			add("config."+key, fmt.Sprintf("required by the %s provider", def.Provider))
		}
	}
	if len(rule.oneOf) > 0 {
		var names, present []string
		for _, alt := range rule.oneOf {
			name := strings.Join(alt, " and ")
			names = append(names, name)
			all := true
			for _, k := range alt {
				all = all && set(k)
			}
			if all {
				present = append(present, alt[0])
			}
		}
		choices := strings.Join(names, " or ")
		switch len(present) {
		case 0:
			add("config."+rule.oneOf[0][0], fmt.Sprintf("required by the %s provider: set %s", def.Provider, choices))
		case 1:
		default:
			add("config."+present[1], fmt.Sprintf("set only one of %s", choices))
		}
	}
}
