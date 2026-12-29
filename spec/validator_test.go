package spec

import (
	"path/filepath"
	"strings"
	"testing"
)

func validProductViewedDef() *EventDef {
	min := 0.0
	return &EventDef{
		Schema:    "https://event-spec.io/schemas/event/v1",
		Name:      "product_viewed",
		Version:   "2-0-0",
		Namespace: "ecommerce",
		EventName: "Product Viewed",
		Status:    StatusActive,
		Type:      TypeTrack,
		Properties: map[string]PropertyDef{
			"product_id":   {Type: PropertyTypeString, Required: true},
			"product_name": {Type: PropertyTypeString, Required: true},
			"category": {
				Type:     PropertyTypeString,
				Required: true,
				Enum:     []string{"clothing", "electronics", "books", "home", "sports", "other"},
			},
			"price":    {Type: PropertyTypeNumber, Required: true, Minimum: &min},
			"currency": {Type: PropertyTypeString, Required: false, Pattern: "^[A-Z]{3}$"},
		},
	}
}

// --- ValidateEventDef ---

func TestValidateEventDef_valid(t *testing.T) {
	errs := ValidateEventDef(validProductViewedDef())
	if len(errs) != 0 {
		t.Errorf("expected no errors, got: %v", errs)
	}
}

func TestValidateEventDef_missingRequiredFields(t *testing.T) {
	def := &EventDef{} // all zero values
	errs := ValidateEventDef(def)

	required := map[string]bool{
		"name":       false,
		"version":    false,
		"namespace":  false,
		"event_name": false,
		"status":     false,
		"type":       false,
	}
	for _, e := range errs {
		required[e.Field] = true
	}
	for field, found := range required {
		if !found {
			t.Errorf("expected error for field %q, but none found", field)
		}
	}
}

func TestValidateEventDef_invalidStatus(t *testing.T) {
	def := validProductViewedDef()
	def.Status = "unknown"
	errs := ValidateEventDef(def)
	if !containsField(errs, "status") {
		t.Error("expected validation error for invalid status")
	}
}

func TestValidateEventDef_invalidType(t *testing.T) {
	def := validProductViewedDef()
	def.Type = "click"
	errs := ValidateEventDef(def)
	if !containsField(errs, "type") {
		t.Error("expected validation error for invalid event type")
	}
}

func TestValidateEventDef_invalidPropertyType(t *testing.T) {
	def := validProductViewedDef()
	def.Properties["bad_prop"] = PropertyDef{Type: "url"}
	errs := ValidateEventDef(def)
	if !containsField(errs, "properties.bad_prop.type") {
		t.Error("expected validation error for invalid property type")
	}
}

func TestValidateEventDef_invalidSchemaVer(t *testing.T) {
	def := validProductViewedDef()
	def.Version = "1.2.0"
	errs := ValidateEventDef(def)
	if !containsField(errs, "version") {
		t.Error("expected validation error for invalid SchemaVer format")
	}
}

func TestValidateEventDef_samplingOutOfRange(t *testing.T) {
	def := validProductViewedDef()
	def.Hooks = &HookConfig{Sampling: &SamplingConfig{Strategy: SamplingRandom, Rate: 1.5}}
	errs := ValidateEventDef(def)
	if !containsField(errs, "hooks.sampling.rate") {
		t.Error("expected validation error for hooks.sampling.rate > 1")
	}
}

func TestValidateEventDef_invalidSamplingStrategy(t *testing.T) {
	def := validProductViewedDef()
	def.Hooks = &HookConfig{Sampling: &SamplingConfig{Strategy: "deterministic", Rate: 0.5}}
	errs := ValidateEventDef(def)
	if !containsField(errs, "hooks.sampling.strategy") {
		t.Error("expected validation error for invalid sampling strategy")
	}
}

func TestValidateEventDef_invalidPropertyPriority(t *testing.T) {
	def := validProductViewedDef()
	def.PropertyPriority = "event_only"
	errs := ValidateEventDef(def)
	if !containsField(errs, "property_priority") {
		t.Error("expected validation error for invalid property_priority")
	}
}

func TestValidateEventDef_fromFile(t *testing.T) {
	path := filepath.Join("testdata", "specs", "ecommerce", "product_viewed", "2-0-0.yaml")
	def, err := LoadEventDef(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	errs := ValidateEventDef(def)
	if len(errs) != 0 {
		t.Errorf("testdata spec should be valid, got errors: %v", errs)
	}
}

// --- BuildJSONSchema ---

func TestBuildJSONSchema(t *testing.T) {
	def := validProductViewedDef()
	schema := BuildJSONSchema(def)

	if schema["$schema"] != "http://json-schema.org/draft-07/schema#" {
		t.Errorf("$schema = %v, want draft-07 URL", schema["$schema"])
	}
	if schema["type"] != "object" {
		t.Errorf("type = %v, want object", schema["type"])
	}
	if schema["title"] != "Product Viewed" {
		t.Errorf("title = %v, want %q", schema["title"], "Product Viewed")
	}

	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("properties is not map[string]any")
	}
	if _, ok := props["product_id"]; !ok {
		t.Error("properties missing product_id")
	}

	required, ok := schema["required"].([]string)
	if !ok {
		t.Fatal("required is not []string")
	}
	requiredSet := make(map[string]bool)
	for _, r := range required {
		requiredSet[r] = true
	}
	for _, name := range []string{"product_id", "product_name", "category", "price"} {
		if !requiredSet[name] {
			t.Errorf("required missing %q", name)
		}
	}
	if requiredSet["currency"] {
		t.Error("currency should not be in required (it is optional)")
	}
}

func TestBuildJSONSchema_enumConstraint(t *testing.T) {
	def := validProductViewedDef()
	schema := BuildJSONSchema(def)
	props := schema["properties"].(map[string]any)
	categorySchema := props["category"].(map[string]any)
	enum, ok := categorySchema["enum"].([]string)
	if !ok || len(enum) != 6 {
		t.Errorf("category enum = %v, want 6 values", categorySchema["enum"])
	}
}

func TestBuildJSONSchema_patternConstraint(t *testing.T) {
	def := validProductViewedDef()
	schema := BuildJSONSchema(def)
	props := schema["properties"].(map[string]any)
	currencySchema := props["currency"].(map[string]any)
	if currencySchema["pattern"] != "^[A-Z]{3}$" {
		t.Errorf("currency pattern = %v, want %q", currencySchema["pattern"], "^[A-Z]{3}$")
	}
}

// --- ValidateEventPayload ---

func TestValidateEventPayload_valid(t *testing.T) {
	def := validProductViewedDef()
	props := map[string]any{
		"product_id":   "SKU-123",
		"product_name": "Blue Widget",
		"category":     "electronics",
		"price":        49.99,
		"currency":     "USD",
	}
	errs := ValidateEventPayload(def, props)
	if len(errs) != 0 {
		t.Errorf("expected no errors for valid payload, got: %v", errs)
	}
}

func TestValidateEventPayload_missingRequired(t *testing.T) {
	def := validProductViewedDef()
	props := map[string]any{
		"product_id": "SKU-123",
		// product_name, category, price missing
	}
	errs := ValidateEventPayload(def, props)
	if len(errs) == 0 {
		t.Error("expected errors for missing required properties, got none")
	}
}

func TestValidateEventPayload_wrongType(t *testing.T) {
	def := validProductViewedDef()
	props := map[string]any{
		"product_id":   "SKU-123",
		"product_name": "Blue Widget",
		"category":     "electronics",
		"price":        "not-a-number", // wrong type
	}
	errs := ValidateEventPayload(def, props)
	if len(errs) == 0 {
		t.Error("expected type error for price, got none")
	}
}

func TestValidateEventPayload_enumViolation(t *testing.T) {
	def := validProductViewedDef()
	props := map[string]any{
		"product_id":   "SKU-123",
		"product_name": "Blue Widget",
		"category":     "furniture", // not in enum
		"price":        49.99,
	}
	errs := ValidateEventPayload(def, props)
	if len(errs) == 0 {
		t.Error("expected enum error for invalid category, got none")
	}
}

func TestValidateEventPayload_patternViolation(t *testing.T) {
	def := validProductViewedDef()
	props := map[string]any{
		"product_id":   "SKU-123",
		"product_name": "Blue Widget",
		"category":     "electronics",
		"price":        49.99,
		"currency":     "usd", // lowercase, violates ^[A-Z]{3}$
	}
	errs := ValidateEventPayload(def, props)
	if len(errs) == 0 {
		t.Error("expected pattern error for lowercase currency, got none")
	}
}

func TestValidateEventPayload_optionalFieldAbsent(t *testing.T) {
	def := validProductViewedDef()
	props := map[string]any{
		"product_id":   "SKU-123",
		"product_name": "Blue Widget",
		"category":     "electronics",
		"price":        49.99,
		// currency absent — optional, should pass
	}
	errs := ValidateEventPayload(def, props)
	if len(errs) != 0 {
		t.Errorf("expected no errors when optional field is absent, got: %v", errs)
	}
}

// --- ValidateWorkspaceConfig ---

func TestValidateWorkspaceConfig_valid(t *testing.T) {
	cfg := &WorkspaceConfig{
		Version:   1,
		Workspace: "my-company",
		Registry:  RegistryConfig{Mode: RegistryModeLocal},
	}
	if errs := ValidateWorkspaceConfig(cfg, "event-spec.yaml"); len(errs) != 0 {
		t.Errorf("expected no errors, got: %v", errs)
	}
}

func TestValidateWorkspaceConfig_missingVersionAndWorkspace(t *testing.T) {
	cfg := &WorkspaceConfig{}
	errs := ValidateWorkspaceConfig(cfg, "event-spec.yaml")
	if !containsField(errs, "version") {
		t.Error("expected error for missing version")
	}
	if !containsField(errs, "workspace") {
		t.Error("expected error for missing workspace")
	}
}

func TestValidateWorkspaceConfig_invalidRegistryMode(t *testing.T) {
	cfg := &WorkspaceConfig{Version: 1, Workspace: "w", Registry: RegistryConfig{Mode: "database"}}
	if !containsField(ValidateWorkspaceConfig(cfg, "f"), "registry.mode") {
		t.Error("expected error for invalid registry.mode")
	}
}

func TestValidateWorkspaceConfig_gitModeRequiresRemote(t *testing.T) {
	cfg := &WorkspaceConfig{Version: 1, Workspace: "w", Registry: RegistryConfig{Mode: RegistryModeGit}}
	if !containsField(ValidateWorkspaceConfig(cfg, "f"), "registry.remote") {
		t.Error("expected error for git mode without remote")
	}
}

func TestValidateWorkspaceConfig_gitValues(t *testing.T) {
	const option = "--upload-pack=touch /tmp/pwned"
	for _, tt := range []struct {
		field string // empty when it is fine
		reg   RegistryConfig
	}{
		{"registry.remote", RegistryConfig{Remote: option}},
		{"registry.branch", RegistryConfig{Remote: "../specs", Branch: option}},
		{"registry.ref", RegistryConfig{Remote: "../specs", Ref: option}},
		{"registry.ref", RegistryConfig{Remote: "../specs", Ref: "main~1"}},
		{"", RegistryConfig{Remote: "https://example.com/org/specs.git", Branch: "main", Ref: "v1.4.0"}},
		{"", RegistryConfig{Remote: "ssh://git@example.com:2222/org/specs.git", Branch: "feature/a-b"}},
		{"", RegistryConfig{Remote: "git@example.com:org/specs.git", Ref: "8c00715"}},
		{"", RegistryConfig{Remote: "work-alias:specs"}},
		{"", RegistryConfig{Remote: `C:\specs\repo.git`}},
		{"", RegistryConfig{Remote: "/srv/git/specs.git"}},
	} {
		tt.reg.Mode = RegistryModeGit
		errs := ValidateWorkspaceConfig(&WorkspaceConfig{Version: 1, Workspace: "w", Registry: tt.reg}, "f")
		if tt.field == "" {
			if len(errs) > 0 {
				t.Errorf("%+v: %v", tt.reg, errs)
			}
			continue
		}
		if len(errs) != 1 || errs[0].Field != tt.field {
			t.Errorf("%+v: got %v, want one error about %s", tt.reg, errs, tt.field)
		}
	}
}

func TestValidateWorkspaceConfig_serverModeRequiresURL(t *testing.T) {
	cfg := &WorkspaceConfig{Version: 1, Workspace: "w", Registry: RegistryConfig{Mode: RegistryModeServer}}
	if !containsField(ValidateWorkspaceConfig(cfg, "f"), "registry.url") {
		t.Error("expected error for server mode without url")
	}
}

// --- ValidateSourceDef ---

func validSourceDef() *SourceDef {
	return &SourceDef{
		Name:       "web-app",
		Language:   "typescript",
		Events:     []string{"ecommerce/**"},
		Output:     SourceOutput{Path: "./src/analytics/generated"},
		SourcePath: "sources/web-app.yaml",
	}
}

func TestValidateSourceDef_valid(t *testing.T) {
	if errs := ValidateSourceDef(validSourceDef()); len(errs) != 0 {
		t.Errorf("expected no errors, got: %v", errs)
	}
}

func TestValidateSourceDef_missingNameAndLanguage(t *testing.T) {
	def := &SourceDef{Output: SourceOutput{Path: "./out"}, SourcePath: "f"}
	errs := ValidateSourceDef(def)
	if !containsField(errs, "name") {
		t.Error("expected error for missing name")
	}
	if !containsField(errs, "language") {
		t.Error("expected error for missing language")
	}
}

// output.path is optional: generate writes to ./generated without it.
func TestValidateSourceDef_outputPathOptional(t *testing.T) {
	def := &SourceDef{Name: "a", Language: "go", SourcePath: "f"}
	if containsField(ValidateSourceDef(def), "output.path") {
		t.Error("output.path should be optional")
	}
}

func TestValidateSourceDef_unknownLanguage(t *testing.T) {
	def := validSourceDef()
	def.Language = "cobol"
	if !containsField(ValidateSourceDef(def), "language") {
		t.Error("expected error for unknown language")
	}
}

// --- ValidateDestinationDef ---

func validDestinationDef() *DestinationDef {
	return &DestinationDef{
		Name:       "amplitude",
		Provider:   "amplitude",
		Config:     map[string]any{"api_key": "${AMPLITUDE_API_KEY}"},
		SourcePath: "destinations/amplitude.yaml",
	}
}

func TestValidateDestinationDef_providerConfig(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider string
		config   map[string]any
		want     []string // "field: message"
	}{
		{"no config", "rudderstack", nil, []string{
			"config.api_key: required by the rudderstack provider",
			"config.data_plane_url: required by the rudderstack provider",
		}},
		{"a reference is set", "posthog", map[string]any{"api_key": "${POSTHOG_API_KEY}"}, nil},
		{"an empty value isn't", "segment", map[string]any{"api_key": " "}, []string{"config.api_key: required by the segment provider"}},
		{"null isn't", "mixpanel", map[string]any{"api_key": nil}, []string{"config.api_key: required by the mixpanel provider"}},
		{"generic-http needs a base URL only", "generic-http", map[string]any{"base_url": "https://x.example"}, nil},
		{"ga4 needs a stream", "ga4", map[string]any{"api_key": "${K}"}, []string{
			"config.measurement_id: required by the ga4 provider: set measurement_id or firebase_app_id",
		}},
		{"ga4 web stream", "ga4", map[string]any{"api_key": "${K}", "measurement_id": "G-1"}, nil},
		{"ga4 app stream", "ga4", map[string]any{"api_key": "${K}", "firebase_app_id": "1:2:android:3"}, nil},
		{"ga4 not both", "ga4", map[string]any{"api_key": "${K}", "measurement_id": "G-1", "firebase_app_id": "1:2:android:3"}, []string{
			"config.firebase_app_id: set only one of measurement_id or firebase_app_id",
		}},
		{"providers set up in code", "noop", nil, nil},
		{"a custom provider", "acme", map[string]any{"x": 1}, nil},
	} {
		def := &DestinationDef{Name: "d", Provider: tc.provider, Config: tc.config, SourcePath: "f"}
		var got []string
		for _, e := range ValidateDestinationDef(def) {
			got = append(got, e.Field+": "+e.Message)
		}
		if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestScaffoldedDestinationsValidate: what new destination writes passes, for every provider.
func TestScaffoldedDestinationsValidate(t *testing.T) {
	for _, provider := range DestinationProviders {
		content, err := ScaffoldDestination("d", provider)
		if err != nil {
			t.Fatal(err)
		}
		def, err := loadDestinationDef(func(string) ([]byte, error) { return content, nil }, "d.yaml")
		if err != nil {
			t.Fatal(err)
		}
		if errs := ValidateDestinationDef(def); len(errs) != 0 {
			t.Errorf("%s: %v", provider, errs)
		}
	}
}

func TestValidateDestinationDef_valid(t *testing.T) {
	if errs := ValidateDestinationDef(validDestinationDef()); len(errs) != 0 {
		t.Errorf("expected no errors, got: %v", errs)
	}
}

func TestValidateDestinationDef_missingName(t *testing.T) {
	def := &DestinationDef{Provider: "amplitude", SourcePath: "f"}
	if !containsField(ValidateDestinationDef(def), "name") {
		t.Error("expected error for missing name")
	}
}

func TestValidateDestinationDef_missingProvider(t *testing.T) {
	def := &DestinationDef{Name: "amp", SourcePath: "f"}
	if !containsField(ValidateDestinationDef(def), "provider") {
		t.Error("expected error for missing provider")
	}
}

// containsField returns true if any ValidationError has the given Field value.
func containsField(errs []ValidationError, field string) bool {
	for _, e := range errs {
		if e.Field == field {
			return true
		}
	}
	return false
}

func TestValidateEventDef_invalidValidationMode(t *testing.T) {
	def := validProductViewedDef()
	def.Hooks = &HookConfig{Validation: &ValidationConfig{Mode: "loose"}}
	if !containsField(ValidateEventDef(def), "hooks.validation.mode") {
		t.Error("expected validation error for hooks.validation.mode")
	}
	def.Hooks.Validation.Mode = ValidationWarn
	if containsField(ValidateEventDef(def), "hooks.validation.mode") {
		t.Error("warn is a valid hooks.validation.mode")
	}
}

func TestValidateEventDef_aliasHasNoProperties(t *testing.T) {
	def := validProductViewedDef()
	def.Type = TypeAlias
	if !containsField(ValidateEventDef(def), "properties") {
		t.Error("expected a properties error for an alias event with properties")
	}
	def.Properties = map[string]PropertyDef{}
	if containsField(ValidateEventDef(def), "properties") {
		t.Error("an alias event with empty properties is valid")
	}
}

func TestValidateSourceDef_auditBlock(t *testing.T) {
	src := &SourceDef{Name: "web", Language: "go", Audit: AuditConfig{Path: "./src", CoverageMin: 80, Report: "html"}}
	for _, e := range ValidateSourceDef(src) {
		if strings.HasPrefix(e.Field, "audit") {
			t.Errorf("valid audit block reported: %v", e)
		}
	}
	src.Audit = AuditConfig{CoverageMin: 120, Report: "pdf"}
	if !containsField(ValidateSourceDef(src), "audit.coverage_min") || !containsField(ValidateSourceDef(src), "audit.report") {
		t.Error("want errors for audit.coverage_min and audit.report")
	}
}

func TestValidateWorkspaceConfig_headAdvice(t *testing.T) {
	for field, tt := range map[string]struct {
		registry RegistryConfig
		want     string
	}{
		"registry.branch": {RegistryConfig{Branch: "HEAD"}, "give the name of the branch to follow"},
		"registry.ref":    {RegistryConfig{Ref: "HEAD"}, "use registry.branch"},
	} {
		tt.registry.Mode, tt.registry.Remote = RegistryModeGit, "../specs"
		errs := ValidateWorkspaceConfig(&WorkspaceConfig{Version: 1, Workspace: "w", Registry: tt.registry}, "f")
		if len(errs) != 1 || errs[0].Field != field || !strings.Contains(errs[0].Message, tt.want) {
			t.Errorf("%s: HEAD gives %v, want one error with %q", field, errs, tt.want)
		}
	}
}
