# Test data

`sample-manifest.bin` and `sample-resources.arsc` are `AndroidManifest.xml` and
`resources.arsc` of an APK that `aapt2` built from `src/`:

```sh
aapt2 compile --dir src/res -o res.zip
aapt2 link -I "$ANDROID_HOME/platforms/android-34/android.jar" \
    --manifest src/AndroidManifest.xml -o sample.apk res.zip
unzip sample.apk AndroidManifest.xml resources.arsc
```
