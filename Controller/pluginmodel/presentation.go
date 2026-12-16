// Package pluginmodel defines the public data contract for plugin presentation.
package pluginmodel

import "encoding/json"

// EndpointDocs documents a capability without changing its wire signature.
type EndpointDocs struct {
	Summary  string            `json:"summary,omitempty"`
	Input    json.RawMessage   `json:"input,omitempty"`
	Output   json.RawMessage   `json:"output,omitempty"`
	Examples []EndpointExample `json:"examples,omitempty"`
}
type EndpointExample struct {
	Name   string          `json:"name,omitempty"`
	Input  json.RawMessage `json:"input,omitempty"`
	Output json.RawMessage `json:"output,omitempty"`
}

type ConfigField struct {
	Type      string          `json:"type"`
	Name      string          `json:"name,omitempty"`
	Label     string          `json:"label,omitempty"`
	Info      string          `json:"info,omitempty"`
	ShowInfo  *bool           `json:"show_info,omitempty"`
	Required  bool            `json:"required,omitempty"`
	Pattern   string          `json:"pattern,omitempty"`
	MinLength *int            `json:"min_length,omitempty"`
	MaxLength *int            `json:"max_length,omitempty"`
	Minimum   *float64        `json:"minimum,omitempty"`
	Maximum   *float64        `json:"maximum,omitempty"`
	Options   []ConfigOption  `json:"options,omitempty"`
	Default   json.RawMessage `json:"default,omitempty"`
}
type ConfigOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type WebPage struct {
	ID      string   `json:"id,omitempty"`
	Calls   []string `json:"calls,omitempty"`
	Title   string   `json:"title,omitempty"`
	Entry   string   `json:"entry"`
	Module  string   `json:"module"`
	Default bool     `json:"default,omitempty"`
}

// SidebarEntry links to an independently declared WebPage.
type SidebarEntry struct {
	Page  string `json:"page"`
	Label string `json:"label,omitempty"`
}
