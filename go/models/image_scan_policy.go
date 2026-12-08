package models

import (
	"context"
	"time"
)

// ImageScanGateMode is which problems of a new image stop a deploy.
type ImageScanGateMode string

const (
	ImageScanGateOff    ImageScanGateMode = "off"
	ImageScanGateOn     ImageScanGateMode = "on"
	ImageScanGateStrict ImageScanGateMode = "strict"
)

// Label is the name of the mode in the UI.
func (m ImageScanGateMode) Label() string {
	switch m {
	case ImageScanGateOff:
		return "Off"
	case ImageScanGateOn:
		return "On"
	case ImageScanGateStrict:
		return "Strict"
	default:
		return string(m)
	}
}

// Description explains what the mode blocks. Nil for off.
func (m ImageScanGateMode) Description() *string {
	var description string
	switch m {
	case ImageScanGateOn:
		description = "Blocks a deploy when the new image adds a problem that attackers are using or are likely to use."
	case ImageScanGateStrict:
		description = "Also blocks critical, high, and counted medium problems that have a fix, and operating systems that no longer get security fixes."
	default:
		return nil
	}

	return &description
}

// ImageScanOnError is what a deploy does when the scan itself fails.
type ImageScanOnError string

const (
	ImageScanOnErrorDeploy ImageScanOnError = "deploy"
	ImageScanOnErrorBlock  ImageScanOnError = "block"
)

// Label is the name of the choice in the UI.
func (e ImageScanOnError) Label() string {
	switch e {
	case ImageScanOnErrorDeploy:
		return "Deploy anyway"
	case ImageScanOnErrorBlock:
		return "Block the deploy"
	default:
		return string(e)
	}
}

// ImageScanPolicy holds the scan rules at one level: instance, team, server, or
// application. A null field inherits from the level above. The instance row has
// a null ScopeType and concrete values.
//
// ScopeType holds the scope's PHP morph name. The morph_to relationship arrives
// with the morph map in M-16.
type ImageScanPolicy struct {
	ID          int64              `json:"id" db:"id"`
	UUID        string             `json:"uuid" db:"uuid"`
	ScopeType   *string            `json:"scope_type" db:"scope_type"`
	ScopeID     *int64             `json:"scope_id" db:"scope_id"`
	GateMode    *ImageScanGateMode `json:"gate_mode" db:"gate_mode"`
	OnScanError *ImageScanOnError  `json:"on_scan_error" db:"on_scan_error"`
	CountMedium *bool              `json:"count_medium" db:"count_medium"`
	CreatedAt   *time.Time         `json:"created_at" db:"created_at"`
	UpdatedAt   *time.Time         `json:"updated_at" db:"updated_at"`
}

// Creating gives the row the public id the PHP BaseModel sets on insert.
func (p *ImageScanPolicy) Creating(_ context.Context) error {
	if p.UUID == "" {
		p.UUID = newPublicID()
	}

	return nil
}
