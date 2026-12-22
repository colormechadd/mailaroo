package templates

// AdminConfigView holds the complete read-only server configuration overview
// displayed on /admin/configuration. All secrets must be redacted before
// constructing this struct.
type AdminConfigView struct {
	OptionCards []ConfigOptionCard
	Sections    []ConfigSection
}

// ConfigOptionCard highlights a pluggable subsystem (e.g. Database, Storage,
// Compression, Classifier) showing the active choice alongside all alternatives.
type ConfigOptionCard struct {
	Title       string
	EnvVar      string
	ActiveLabel string
	ActiveDetail string
	Choices     []ConfigChoice
}

// ConfigChoice is one selectable option within a ConfigOptionCard.
type ConfigChoice struct {
	Label       string
	Value       string
	Description string
	Active      bool
}

// ConfigSection groups related environment settings into a card table.
type ConfigSection struct {
	Title       string
	Description string
	Rows        []ConfigRow
}

// ConfigRow describes one configuration knob, its current value, and available options.
type ConfigRow struct {
	Label       string
	EnvVar      string
	Value       string
	Options     string
	StatusTone  string // "", "active", "muted", "warn"
	IsSecret    bool
}
