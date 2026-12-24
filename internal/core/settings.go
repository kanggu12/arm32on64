package core

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// SettingKeys are the settings keys in the order people read them.
var SettingKeys = []string{KeyFrameRate, KeyPacing, KeyLatency, KeyUnityFPS, KeyScale, KeyUpscale, KeySharpness, KeyAntialias,
	KeyBrightness, KeyContrast, KeySaturation, KeyHUD, KeyAccuracy, KeyCodeCache, KeyStats, KeyTrace, KeyVulkan, KeyRaiseTarget}

// SettingInfo describes one setting for help text and the interface.
type SettingInfo struct {
	Key     string   `json:"key"`          // the key
	Default string   `json:"default"`      // what "" means
	Values  []string `json:"values"`       // the words it takes; a rate is also allowed where Rate is true, a percentage where Max is over 0
	Rate    bool     `json:"rate"`         // whether a whole number of frames per second is allowed
	Min     int      `json:"min"`          // the least percentage allowed
	Max     int      `json:"max"`          // and the most; 0 for a setting that takes none
	Packing bool     `json:"packing_only"` // whether only packing reads it (Set on a device refuses it)
	Help    string   `json:"help"`         // what it does, in a few words (help tables keep it under 40 characters)
}

// Settings' descriptions, by key.
var settingInfo = map[string]SettingInfo{
	KeyFrameRate:   {Default: "auto", Values: []string{"auto", "0", "off"}, Rate: true, Help: "frame rate: auto is 60, or what unityfps asks for"},
	KeyPacing:      {Default: "on", Values: []string{"on", "off"}, Help: "hold frames to whole refreshes"},
	KeyLatency:     {Default: "normal", Values: []string{"normal", "low"}, Help: "low can show touches sooner"},
	KeyUnityFPS:    {Default: "off", Values: []string{"off", "auto"}, Rate: true, Help: "raise a Unity game's own frame cap"},
	KeyScale:       {Default: "100", Values: []string{"auto"}, Min: 50, Max: 200, Help: "frame size in %; auto goes by the GPU"},
	KeyUpscale:     {Default: "fsr", Values: []string{"fsr", "nis", "linear"}, Help: "what enlarges a scale under 100"},
	KeySharpness:   {Default: "50", Max: 100, Help: "how much fsr and nis sharpen"},
	KeyAntialias:   {Default: "off", Values: []string{"off", "fxaa", "smaa"}, Help: "smooth the stairs on slanted edges"},
	KeyBrightness:  {Default: "100", Max: 200, Help: "percent of what the app draws"},
	KeyContrast:    {Default: "100", Max: 200, Help: "percent of what the app draws"},
	KeySaturation:  {Default: "100", Max: 200, Help: "percent of what the app draws, 0 is gray"},
	KeyHUD:         {Default: "off", Values: []string{"on", "off"}, Help: "frame rate and times over the app"},
	KeyAccuracy:    {Default: "fast", Values: []string{"fast", "exact"}, Help: "exact turns the CPU shortcuts off"},
	KeyCodeCache:   {Default: "on", Values: []string{"on", "off"}, Help: "keep translations for the next start"},
	KeyVulkan:      {Default: "auto", Values: []string{"auto", "on", "off"}, Help: "Vulkan: auto gives it where needed"},
	KeyStats:       {Default: "off", Values: []string{"on", "off"}, Help: "log performance every 5 seconds"},
	KeyTrace:       {Default: "off", Values: []string{"on", "off"}, Help: "log signals, loads and calls to the phone"},
	KeyRaiseTarget: {Default: "on", Values: []string{"on", "off"}, Packing: true, Help: "raise a target below 24"},
}

// TakenValue is a setting's value as the runtime takes it from any source
// (runtime/src/settings_text.h): without the white space at its ends, the letters A to Z
// in lower case, so that "Exact" is exact; for a setting of on and off, also yes, true and
// 1 as on and no, false and 0 as off, as the runtime's setting_on reads them. Settings that
// list, the interface and the settings panel on the phone show go through it, so all three
// show what the runtime runs.
func TakenValue(key, value string) string {
	v := LowerASCII(TrimBlank(value))
	if info, ok := settingInfo[key]; ok && len(info.Values) == 2 && info.Values[0] == "on" && info.Values[1] == "off" {
		switch v {
		case "on", "yes", "true", "1":
			return "on"
		case "off", "no", "false", "0":
			return "off"
		}
	}
	return v
}

// MostRate is the most a rate may be, frames a second, as the runtime takes one (settings_text.h, kMostRate).
const MostRate = 1000

// plainNumber is a whole number as the panel and the command line write one: decimal digits, none before a nonzero one.
var plainNumber = regexp.MustCompile(`^(?:0|[1-9][0-9]*)$`)

// signedNumber is a whole number as the C library's strtol reads one whole: a sign, then digits, however many.
var signedNumber = regexp.MustCompile(`^[+-]?[0-9]+$`)

// RunsWith is the value with which the runtime of this version runs a setting, given one from any source: TakenValue of
// it where the setting has that value, a percentage past an end of the setting's range as that end, and for anything else,
// which the runtime takes as unset, the setting's default (runtime/src/settings.cpp, unity.cpp, own_frame.cpp; the
// settings panel on the phone goes by the same, Store.runs). A rate is a whole number from 0 to 1000, written plainly
// (settings_rate): 1e3, 0x3c, 59.94 and 060 are none. "" for a value that is blank, which the runtime passes over for the
// next source, and for a key that is no setting.
func RunsWith(key, value string) string {
	info, ok := settingInfo[key]
	v := TakenValue(key, value)
	if !ok || v == "" {
		return ""
	}
	// A word the setting has, also the code cache's own check, which compares every block it takes.
	if slices.Contains(info.Values, v) || key == KeyCodeCache && v == "check" {
		return v
	}
	switch {
	case info.Rate:
		// unityfps has no 0 of its own: it is off to the runtime, its default.
		if n, err := strconv.Atoi(v); err == nil && plainNumber.MatchString(v) && n >= 1 && n <= MostRate {
			return v
		}
	case info.Max > 0:
		if p, ok := Percent(key, v); ok {
			return p
		}
	}
	return info.Default
}

// Percent is a value of a percentage setting as the runtime reads it with strtol, which every version did: a whole number
// with a sign or none, and the range's end for one past it, however long it is. False for anything else.
func Percent(key, value string) (string, bool) {
	info, ok := settingInfo[key]
	if !ok || info.Max == 0 || !signedNumber.MatchString(value) {
		return "", false
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		// Too long for strtol too, which gives the end of its range.
		n = math.MaxInt64
		if strings.HasPrefix(value, "-") {
			n = math.MinInt64
		}
	}
	return strconv.FormatInt(min(max(n, int64(info.Min)), int64(info.Max)), 10), true
}

// LowerASCII is s with the letters A to Z in lower case and every other byte as it is, as
// the runtime lowers keys and values: a letter outside ASCII is no word a setting takes.
func LowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c - 'A' + 'a'
		}
	}
	return string(b)
}

// TrimBlank is s without the bytes up to the space at its ends, spaces, tabs, NUL and the
// other control bytes, as the runtime trims a key and a value (runtime/src/settings_text.h).
func TrimBlank(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return r <= ' ' })
}

// Setting returns the description of a key, and whether the key exists.
func Setting(key string) (SettingInfo, bool) {
	s, ok := settingInfo[key]
	s.Key = key
	// A list in JSON, not null, for a setting that takes a number alone.
	if s.Values == nil {
		s.Values = []string{}
	}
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
		// A number in its plain form: "060" is 60, as the runtime and the device read it.
		if n, err := strconv.Atoi(value); err == nil && (info.Rate || info.Max > 0) {
			value = strconv.Itoa(n)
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
	least, most := i.Min, i.Max
	if i.Rate {
		// A rate a display can have: 1 to 1000 frames per second.
		least, most = 1, 1000
	}
	n, err := strconv.Atoi(value)
	return most > 0 && err == nil && n >= least && n <= most
}

// takes says in words what values a setting takes.
func (i SettingInfo) takes() string {
	words := strings.Join(i.Values, ", ")
	if i.Rate {
		return words + " or a rate such as 60"
	}
	if i.Max > 0 {
		if words != "" {
			words += " or "
		}
		return fmt.Sprintf("%sa percentage from %d to %d", words, i.Min, i.Max)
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
