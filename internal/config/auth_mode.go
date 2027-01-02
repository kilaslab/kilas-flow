package config

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// AuthMode is what auth.enabled asks for.
type AuthMode string

const (
	// AuthAuto leaves the question to the state the server keeps in its
	// database; see internal/signin.
	AuthAuto AuthMode = "auto"
	// AuthOn always requires a sign-in.
	AuthOn AuthMode = "true"
	// AuthOff never does.
	AuthOff AuthMode = "false"
)

// normalize maps every spelling that used to be read as a boolean onto the
// three modes, so a file or an environment written for an older version means
// what it meant. Empty is a setting nobody filled in, such as an unset variable
// a Compose file passes on.
func (mode AuthMode) normalize() AuthMode {
	value := strings.TrimSpace(string(mode))
	if value == "" || strings.EqualFold(value, string(AuthAuto)) {
		return AuthAuto
	}
	on, err := strconv.ParseBool(value)
	switch {
	case err != nil:
		return mode
	case on:
		return AuthOn
	default:
		return AuthOff
	}
}

func (mode AuthMode) validate() error {
	switch mode.normalize() {
	case AuthAuto, AuthOn, AuthOff:
		return nil
	default:
		return fmt.Errorf("auth.enabled %q must be auto, true or false", string(mode))
	}
}

// Automatic is a switch that may also be left to the server: auto, true or false.
type Automatic string

// The three positions of an Automatic.
const (
	Auto Automatic = "auto"
	On   Automatic = "true"
	Off  Automatic = "false"
)

func (automatic Automatic) normalize() Automatic {
	return Automatic(AuthMode(automatic).normalize())
}

func validatePublishedOn(raw string) error {
	if raw == "" {
		return nil
	}
	_, port, err := net.SplitHostPort(raw)
	if err == nil {
		_, err = strconv.ParseUint(port, 10, 16)
	}
	if err != nil {
		return fmt.Errorf("server.published_on %q must be an address and a port, such as 127.0.0.1:8080", raw)
	}
	return nil
}
