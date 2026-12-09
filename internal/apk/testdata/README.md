# Test data

`split-manifest.bin` is the `AndroidManifest.xml` of a split APK that `aapt2` built from
`src/AndroidManifest.xml`:

```sh
aapt2 link -I "$ANDROID_HOME/platforms/android-34/android.jar" \
    --manifest src/AndroidManifest.xml -o split.apk
unzip split.apk AndroidManifest.xml
```
