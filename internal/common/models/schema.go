package models

// FieldCondition is a declarative form visibility/required condition evaluated
// by clients (and available to server-side validation) against the current
// profile document.
type FieldCondition struct {
	Field    string `json:"field"`
	Operator string `json:"operator"`
	Value    any    `json:"value,omitempty"`
}

// Visibility combines field conditions. All conditions (when present) and at
// least one Any condition (when present) must match.
type Visibility struct {
	All []FieldCondition `json:"all,omitempty"`
	Any []FieldCondition `json:"any,omitempty"`
}

// Condition builds a single field condition.
func Condition(field, operator string, value any) FieldCondition {
	return FieldCondition{Field: field, Operator: operator, Value: value}
}

// When builds a Visibility requiring one condition.
func When(field, operator string, value any) *Visibility {
	return &Visibility{All: []FieldCondition{Condition(field, operator, value)}}
}

// WhenAll builds a Visibility requiring every condition.
func WhenAll(conditions ...FieldCondition) *Visibility {
	return &Visibility{All: conditions}
}

// WhenAny builds a Visibility requiring any condition.
func WhenAny(conditions ...FieldCondition) *Visibility {
	return &Visibility{Any: conditions}
}

// FieldOption is one select option.
type FieldOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// FieldSchema describes one dynamic connection form field. Keys are dot paths
// into the persisted connection profile document (for example
// "connection.endpoint" or "credentials.api_key").
type FieldSchema struct {
	Key             string        `json:"key"`
	Label           string        `json:"label"`
	Type            string        `json:"type"` // text, number, checkbox, select, textarea, secret
	Section         string        `json:"section,omitempty"`
	Placeholder     string        `json:"placeholder,omitempty"`
	Help            string        `json:"help,omitempty"`
	Default         any           `json:"default,omitempty"`
	Options         []FieldOption `json:"options,omitempty"`
	ValueType       string        `json:"value_type,omitempty"` // boolean, string, number
	Required        bool          `json:"required,omitempty"`
	VisibleWhen     *Visibility   `json:"visible_when,omitempty"`
	RequiredWhen    *Visibility   `json:"required_when,omitempty"`
	Secret          bool          `json:"secret,omitempty"`
	EnvRef          bool          `json:"env_ref,omitempty"`
	EnvPlaceholder  string        `json:"env_placeholder,omitempty"`
	ClearWhenHidden bool          `json:"clear_when_hidden,omitempty"`
	Transform       string        `json:"transform,omitempty"` // e.g. ssm_param wraps scalar in []string
}

// FormSection groups fields in the dynamic connection editor.
type FormSection struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Description   string `json:"description,omitempty"`
	OptionalGroup string `json:"optional_group,omitempty"` // dot path removed when the optional group is toggled off
	OptionalCheck string `json:"optional_check,omitempty"` // dot path that determines whether the group is enabled initially
	ToggleLabel   string `json:"toggle_label,omitempty"`
	ToggleHelp    string `json:"toggle_help,omitempty"`
}
