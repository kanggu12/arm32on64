# Test data

`split-manifest.bin` is the `AndroidManifest.xml` of a split APK that `aapt2` built from
`src/AndroidManifest.xml`:

```sh
aapt2 link -I "$ANDROID_HOME/platforms/android-34/android.jar" \
    --manifest src/AndroidManifest.xml -o split.apk
unzip split.apk AndroidManifest.xml
```

`backup-rules.apk` is an app with rules for Android's backups (`android:fullBackupContent`), and other rules from
Android 9 on, built from `src/backup-rules`:

```sh
aapt2 compile --dir src/backup-rules/res -o res.zip
aapt2 link -I "$ANDROID_HOME/platforms/android-34/android.jar" \
    --manifest src/backup-rules/AndroidManifest.xml -o backup-rules.apk res.zip
```

`pool-bomb.apk` is `backup-rules.apk` with a manifest of 16 MB whose string pool has two million offsets, all to one
string of four million letters: 17 KB that would come to 8 TB of strings read the way they were before 0.4.1.

`label-escape.apk` is `backup-rules.apk` whose label, version name and package hold terminal escape sequences: one that
sets the clipboard, one that sets the window's title, one that erases the line, and a color.
