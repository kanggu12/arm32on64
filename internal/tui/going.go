package tui

import (
	"slices"
	"strings"

	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
)

// going is how the chosen app gets on a device.
type going int

const (
	goesNowhere  going = iota // it does not: the device is not ready, or cannot run it
	goesPacked                // packed, with the settings chosen for it
	goesPlain                 // packed, and no setting asked: the device runs its 32-bit code itself, where none applies
	goesAsIs                  // the original, unchanged
	goesWithData              // packed, and its data put in place
)

// verdict is how the app gets on a device and how the device's row says it:
// in full, and in fewer words for where there is no room.
type verdict struct {
	going
	cat         category
	word, short string
}

// fileKnown reports whether the app file is chosen and read: until then
// every device that is ready may be where it goes.
func (m model) fileKnown() bool { return m.wiz.step > wFile && !m.wiz.inspecting }

// goingTo is how the chosen app gets on a device, as far as can be told
// before anything is packed or installed.
func (m model) goingTo(d core.Device) verdict {
	if m.withData() {
		return m.takenTo(d)
	}
	cat, word, _ := deviceVerdict(d)
	is := func(g going, cat category, word, short string) verdict { return verdict{g, cat, word, short} }
	if !ready(d) {
		return is(goesNowhere, cat, word, word)
	}
	if !m.fileKnown() {
		return is(goesPacked, cat, word, word)
	}
	info := m.wiz.info
	v, _ := info.Verdict()
	packable := needsPacking(info)
	// Whether the device runs some of the app's own code. An app without any
	// runs everywhere; an x86_64 emulator's own 32-bit mode is not what a
	// test build is for. A packed app's 64-bit folder has the runtime alone.
	own := info.ABIs
	if renews(info) {
		own = slices.DeleteFunc(slices.Clone(own), func(abi string) bool { return abiBits(abi) == "64-bit" })
	}
	runs := len(info.ABIs) == 0 || slices.ContainsFunc(own, func(abi string) bool { return slices.Contains(d.ABIs, abi) })
	if packable && testBuild(d) {
		runs = false
	}
	lacks := "runs no " + strings.Join(info.ABIs, " or ") + " code"
	before := "needs " + androidOf(info.MinSDK)
	switch {
	case v == core.CannotPack:
		return is(goesNowhere, catOff, "cannot be packed", "cannot be packed")
	case !runs && !packable:
		return is(goesNowhere, catOff, lacks, lacks)
	case runs && d.SDK < info.MinSDK:
		return is(goesNowhere, catOff, before, before)
	case !packable:
		// The same on every device: nothing to say beside its Android.
		return is(goesAsIs, catNative, "", "")
	case runs && renews(info):
		// It is no original, and gets this version's runtime with the rest.
		return is(goesPlain, catNative, "runs natively: packed again", "packed again")
	case runs && info.TargetSDK < lowestTarget(d.SDK):
		// Android refuses the original there for the old Android it was made
		// for, which packing raises.
		say := "packed for " + androidOf(d.SDK)
		return is(goesPlain, catNative, "runs natively: "+say, say)
	case runs && m.packedOn(d):
		// The original would not install over it: another key signed that.
		return is(goesPlain, catNative, "runs natively: updates the packed app", "updates the packed app")
	case runs && len(info.OBBs) > 0 && d.SDK >= keepsObbSDK:
		// The original would come without them: only the app writes its
		// folder there, and a packed one takes them in.
		say := "packed for its expansion files"
		return is(goesPlain, catNative, "runs natively: "+say, say)
	case runs && !m.appsKnown(d.Serial):
		// Whether the packed app is there decides it: a moment later.
		return is(goesNowhere, catOff, readingWord, readingWord)
	case runs && m.appsErr[d.Serial] != nil:
		// A packed one goes over the packed app too, should it be there.
		return is(goesPlain, catNative, "runs natively: packed, its apps were not read", "packed, its apps were not read")
	case runs:
		return is(goesAsIs, catNative, "runs natively: installs the original", "installs the original")
	case d.PackABI == "":
		return is(goesNowhere, catOff, lacks, lacks)
	case d.SDK < bootstrap.MinSDK:
		before = "needs " + androidOf(bootstrap.MinSDK)
		return is(goesNowhere, catOff, before, before)
	case testBuild(d):
		// Not what a phone gets: say so where it is chosen.
		return is(goesPacked, catNeeds, d.PackABI+" test build", d.PackABI+" test build")
	}
	return is(goesPacked, cat, word, word)
}

// undecided reports whether how the app gets on a device hangs on what the
// device has still to say.
func (m model) undecided(d core.Device) bool { return m.goingTo(d).word == readingWord }

// packedOn reports whether the chosen app is on a device already, packed.
func (m model) packedOn(d core.Device) bool {
	return slices.ContainsFunc(m.apps[d.Serial], func(a core.InstalledApp) bool { return a.Package == m.wiz.info.Package })
}

// keepsObbSDK is Android 11, the first that keeps the folder of an app's
// expansion files from adb's shell.
const keepsObbSDK = 30

// lowestTarget is the lowest target SDK an Android installs an app with:
// Android 14 was the first to refuse any.
func lowestTarget(sdk int) int {
	switch {
	case sdk >= 35:
		return 24
	case sdk == 34:
		return 23
	}
	return 0
}

// going is how the chosen app gets where it goes: what was decided when the
// work began, once it has, and until a device is chosen or suggested as to
// one that needs arm32on64.
func (m model) going() going {
	switch {
	case m.wiz.step >= wPacking && m.wiz.run != nil:
		return m.wiz.run.going
	case m.withData():
		return goesWithData
	case !m.fileKnown():
		return goesPacked
	case runsAsIs(m.wiz.info):
		return goesAsIs
	case m.wiz.to.dev.Serial != "":
		if g := m.goingTo(m.wiz.to.dev).going; g != goesNowhere {
			return g
		}
	}
	return goesPacked
}

// asIs reports whether the chosen file is installed unchanged: an app that
// runs on any phone, one packed before, or one for a device that runs its
// 32-bit code itself.
func (m model) asIs() bool { return m.going() == goesAsIs }
