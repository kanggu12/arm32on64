package axml

import "errors"

// Info is what a manifest says about its app.
type Info struct {
	Package     string            // the package name (plain attribute "package")
	Split       string            // the split's name for a split APK, "" for a base APK
	NeedsSplits bool              // whether Android refuses the APK without its splits
	NamesSplits bool              // whether an app store's tools marked it as the base of an app in several APKs
	VersionCode int64             // android:versionCode, 0 when missing
	VersionName string            // android:versionName when it is text
	MinSDK      int               // android:minSdkVersion, 1 when missing (Android's default)
	TargetSDK   int               // android:targetSdkVersion, MinSDK when missing (Android's default)
	TargetSet   bool              // whether the manifest says targetSdkVersion itself
	Label       string            // the application label when it is text
	LabelRef    uint32            // the application label's resource ID when it is a reference
	IconRef     uint32            // the application icon's resource ID, 0 for none
	RoundIcon   uint32            // the round icon's resource ID, 0 for none
	HasCode     bool              // android:hasCode, true unless the manifest says false
	Permissions []string          // the names of <uses-permission> elements
	MetaData    map[string]string // <meta-data> under <application> with text values
}

// Info reads what pack and inspect need from a parsed manifest.
func (d *Document) Info() (Info, error) {
	m := d.First("manifest")
	if m == nil {
		return Info{}, errors.New("the manifest has no <manifest> element")
	}
	info := Info{MinSDK: 1, HasCode: true, MetaData: map[string]string{}}
	info.Package, _ = d.Plain(m, "package")
	info.Split, _ = d.Plain(m, "split")
	// Android 9's word for it, and the list of split types Android 13 reads.
	required, _ := d.Int(m, AttrIsSplitRequired)
	types, _ := d.String(m, AttrRequiredSplits)
	info.NeedsSplits = required != 0 || types != ""
	if v, ok := d.Int(m, AttrVersionCode); ok {
		// The code is unsigned in Android's eyes: a negative int32 is a large code.
		info.VersionCode = int64(uint32(v))
	}
	info.VersionName, _ = d.String(m, AttrVersionName)
	if sdk := d.First("uses-sdk"); sdk != nil {
		if v, ok := d.Int(sdk, AttrMinSdkVersion); ok {
			info.MinSDK = int(v)
		}
		if v, ok := d.Int(sdk, AttrTargetSdkVersion); ok {
			info.TargetSDK = int(v)
			info.TargetSet = true
		}
	}
	// Without its own target, an app targets its minimum, as Android reads it.
	if !info.TargetSet {
		info.TargetSDK = info.MinSDK
	}
	if app := d.First("application"); app != nil {
		info.Label, _ = d.String(app, AttrLabel)
		info.LabelRef, _ = d.Ref(app, AttrLabel)
		info.IconRef, _ = d.Ref(app, AttrIcon)
		info.RoundIcon, _ = d.Ref(app, AttrRoundIcon)
		if v, ok := d.Int(app, AttrHasCode); ok {
			info.HasCode = v != 0
		}
		for _, md := range d.Children(app, "meta-data") {
			name, _ := d.String(md, AttrName)
			// A truth value here, and a list of them under the name without .required.
			if name == "com.android.vending.splits.required" {
				info.NamesSplits = true
			}
			value, ok := d.String(md, AttrValue)
			// Only text values: numbers and references are not markers.
			if name != "" && ok {
				info.MetaData[name] = value
			}
		}
	}
	for _, p := range d.Elements("uses-permission") {
		if name, ok := d.String(p, AttrName); ok {
			info.Permissions = append(info.Permissions, name)
		}
	}
	return info, nil
}

// SetTargetSDK sets android:targetSdkVersion, adding <uses-sdk> when the manifest has
// none.
func (d *Document) SetTargetSDK(v int) error { return d.setUsesSDK(AttrTargetSdkVersion, v) }

// SetMinSDK sets android:minSdkVersion, adding <uses-sdk> when the manifest has none.
func (d *Document) SetMinSDK(v int) error { return d.setUsesSDK(AttrMinSdkVersion, v) }

// setUsesSDK sets one attribute of <uses-sdk>, adding the element when it is missing.
func (d *Document) setUsesSDK(id uint32, v int) error {
	sdk := d.First("uses-sdk")
	if sdk == nil {
		m := d.First("manifest")
		if m == nil {
			return errors.New("the manifest has no <manifest> element")
		}
		sdk = d.NewElement("uses-sdk")
		if err := d.AddChild(m, sdk); err != nil {
			return err
		}
	}
	d.SetInt(sdk, id, int32(v))
	return nil
}

// AddMetaData adds <meta-data android:name android:value> as the first child of
// <application>, or changes the value of one that has that name.
func (d *Document) AddMetaData(name, value string) error {
	app := d.First("application")
	if app == nil {
		return errors.New("the manifest has no <application> element")
	}
	for _, md := range d.Children(app, "meta-data") {
		if n, _ := d.String(md, AttrName); n == name {
			d.SetString(md, AttrValue, value)
			return nil
		}
	}
	md := d.NewElement("meta-data")
	d.SetString(md, AttrName, name)
	d.SetString(md, AttrValue, value)
	return d.AddChild(app, md)
}

// AddProvider adds a content provider as the first child of <application>, with an init
// order above everything else so it starts first. With a permission, the provider is
// exported to callers that hold that permission; without one, it is not exported. A
// provider of that class already there gets these values.
func (d *Document) AddProvider(class, authority, permission string, initOrder int32) error {
	return d.addProvider(class, authority, permission, permission != "", initOrder)
}

// AddOpenProvider adds a content provider that any app may call, as the first child of <application>, or changes the one
// of the same class that is there: exported without a permission, for a provider that checks who calls it itself. Its
// init order is the default.
func (d *Document) AddOpenProvider(class, authority string) error {
	return d.addProvider(class, authority, "", true, 0)
}

// addProvider is AddProvider and AddOpenProvider: exported says whether other apps may call it at all.
func (d *Document) addProvider(class, authority, permission string, exported bool, initOrder int32) error {
	app := d.First("application")
	if app == nil {
		return errors.New("the manifest has no <application> element")
	}
	var p *Node
	for _, q := range d.Children(app, "provider") {
		if n, _ := d.String(q, AttrName); n == class {
			p = q
		}
	}
	there := p != nil
	if !there {
		p = d.NewElement("provider")
		d.SetString(p, AttrName, class)
	}
	if permission != "" {
		d.SetString(p, AttrPermission, permission)
	}
	d.SetBool(p, AttrExported, exported)
	d.SetString(p, AttrAuthorities, authority)
	d.SetInt(p, AttrInitOrder, initOrder)
	if there {
		return nil
	}
	return d.AddChild(app, p)
}

// Activity is what AddActivity declares of an activity besides its class.
type Activity struct {
	Theme       uint32 // the theme, a resource of Android's own; 0 for the app's
	Permission  string // what a caller from another app must hold; "" for an activity no other app may start
	Orientation int32  // android:screenOrientation, such as 3 for "behind"
	Changes     uint32 // android:configChanges: the changes it takes without being started again
	NoHistory   bool   // ends once it is left
	NoRecents   bool   // never listed among the recent apps by itself
	Accelerated bool   // drawn on the GPU, whatever the application says
}

// AddActivity adds an activity as the first child of <application>, with the values a. With a permission it is exported
// to callers that hold that permission, and the app itself starts it all the same; without one it is not exported. An
// activity of that class already there gets these values.
func (d *Document) AddActivity(class string, a Activity) error {
	app := d.First("application")
	if app == nil {
		return errors.New("the manifest has no <application> element")
	}
	var e *Node
	for _, q := range d.Children(app, "activity") {
		if n, _ := d.String(q, AttrName); n == class {
			e = q
		}
	}
	there := e != nil
	if !there {
		e = d.NewElement("activity")
		d.SetString(e, AttrName, class)
	}
	if a.Theme != 0 {
		d.SetRef(e, AttrTheme, a.Theme)
	}
	if a.Permission != "" {
		d.SetString(e, AttrPermission, a.Permission)
	}
	d.SetBool(e, AttrExported, a.Permission != "")
	d.SetInt(e, AttrOrientation, a.Orientation)
	d.SetFlags(e, AttrConfigChanges, a.Changes)
	d.SetBool(e, AttrNoHistory, a.NoHistory)
	d.SetBool(e, AttrExcludeRecents, a.NoRecents)
	d.SetBool(e, AttrHardwareAccel, a.Accelerated)
	if there {
		return nil
	}
	return d.AddChild(app, e)
}
