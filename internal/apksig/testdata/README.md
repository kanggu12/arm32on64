# Test data

Copies of `../../apk/testdata/backup-rules.apk`, each signed in one of the ways apps are, with keys made for these tests
alone by the JDK's `keytool` (`-dname "CN=NAME, O=Example"`). `NAME.der` is the certificate of key `NAME`.

| File | Signed with |
|:---|:---|
| `v1-sha1-rsa.apk` | the JAR signature alone, RSA and SHA-1, as apps for Android before 4.3 are |
| `v1-ec.apk`, `v1-dsa.apk` | the JAR signature alone, with an EC and a DSA key |
| `v1-two.apk` | the JAR signature of two signers, `rsa` and `two` |
| `jarsigner-sha1.apk`, `jarsigner-sha256.apk` | the JDK's `jarsigner`, which signs the attributes of the signature too |
| `v123-rsa.apk` | the JAR signature and the v2 and v3 schemes, as `apksigner` signs by default |
| `v23-ec.apk`, `v23-dsa.apk` | the v2 and v3 schemes alone, with an EC and a DSA key |
| `rotated-v3.apk` | `old` for the JAR signature and v2, `new` in v3 with the lineage from `old` |
| `rotated-v31.apk` | the same with `new` in v3.1 for Android 13 and later, and `old` in v3 for Android before it |

```sh
apksigner sign --ks rsa.jks --v1-signing-enabled true --v2-signing-enabled false --v3-signing-enabled false \
    --min-sdk-version 9 --out v1-sha1-rsa.apk backup-rules.apk
apksigner rotate --out lineage.bin --old-signer --ks old.jks --new-signer --ks new.jks
apksigner sign --ks old.jks --next-signer --ks new.jks --lineage lineage.bin --rotation-min-sdk-version 28 \
    --min-sdk-version 24 --out rotated-v3.apk backup-rules.apk
jarsigner -keystore rsa.jks -sigalg SHA1withRSA -digestalg SHA1 jarsigner-sha1.apk rsa
```

The others are made the same way, with the options the table names.
