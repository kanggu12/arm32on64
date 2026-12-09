package core

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// SettingKeys are the settings keys in the order people read them.
var SettingKeys = []string{KeyFrameRate, KeyPacing, KeyUnityFPS, KeyHUD, KeyAccuracy, KeyStats, KeyTrace, KeyRaiseTarget}

// SettingInfo describes one setting for help text and the interface.
type SettingInfo struct {
	Key     string   // the key
	Default string   // what "" means
	Values  []string // the words it takes; a rate is also allowed where Rate is true
	Rate    bool     // whether a whole number of frames per second is allowed
	Packing bool     // whether only packing reads it (Set on a device has no effect)
	Help    string   // one line on what it does
}

// Settings' descriptions, by key.
var settingInfo = map[string]SettingInfo{
	KeyFrameRate:   {KeyFrameRate, "auto", []string{"auto", "0", "off"}, true, false, "frame rate to ask the display for: auto follows the display, 0 or off leaves the app's"},
	KeyPacing:      {KeyPacing, "on", []string{"on", "off"}, false, false, "hold each frame to whole display refreshes"},
	KeyUnityFPS:    {KeyUnityFPS, "off", []string{"off", "auto"}, true, false, "raise a Unity app's own frame cap"},
	KeyHUD:         {KeyHUD, "off", []string{"on", "off"}, false, false, "draw frame rate and frame times over the app"},
	KeyAccuracy:    {KeyAccuracy, "fast", []string{"fast", "exact"}, false, false, "exact turns the unsafe speed-ups off"},
	KeyStats:       {KeyStats, "off", []string{"on", "off"}, false, false, "log performance every five seconds"},
	KeyTrace:       {KeyTrace, "off", []string{"on", "off"}, false, false, "log signal traffic and hang dumps"},
	KeyRaiseTarget: {KeyRaiseTarget, "on", []string{"on", "off"}, false, true, "raise a target SDK too low to install on new Android"},
}

// Setting returns the description of a key, and whether the key exists.
func Setting(key string) (SettingInfo, bool) {
	s, ok := settingInfo[key]
	return s, ok
}

// Validate checks every key and value, and returns the settings with keys and values in
// lower case. A value of "" stays: it means the default.
func (s Settings) Validate() (Settings, error) {
	out := Settings{}
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	// Sorted, so the first error is always the same one.
	sort.Strings(keys)
	for _, k := range keys {
		key := strings.ToLower(strings.TrimSpace(k))
		value := strings.ToLower(strings.TrimSpace(s[k]))
		info, ok := settingInfo[key]
		if !ok {
			return nil, fmt.Errorf("%q is not a setting: the settings are %s", k, strings.Join(SettingKeys, ", "))
		}
		if value != "" && !info.allows(value) {
			return nil, fmt.Errorf("%s cannot be %q: it takes %s", key, s[k], info.takes())
		}
		out[key] = value
	}
	return out, nil
}

// allows reports whether value is one this setting takes.
func (i SettingInfo) allows(value string) bool {
	for _, v := range i.Values {
		if v == value {
			return true
		}
	}
	if i.Rate {
		// A rate a display can have: 1 to 1000 frames per second.
		n, err := strconv.Atoi(value)
		return err == nil && n >= 1 && n <= 1000
	}
	return false
}

// takes says in words what values a setting takes.
func (i SettingInfo) takes() string {
	words := strings.Join(i.Values, ", ")
	if i.Rate {
		return words + " or a rate such as 60"
	}
	return words
}

// ParseSettings reads key=value arguments, as the command line takes them.
func ParseSettings(args []string) (Settings, error) {
	s := Settings{}
	for _, a := range args {
		k, v, ok := strings.Cut(a, "=")
		if !ok {
			return nil, fmt.Errorf("%q is not key=value", a)
		}
		s[k] = v
	}
	return s.Validate()
}
