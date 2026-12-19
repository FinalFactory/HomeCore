# HomeCore for Android

Native portrait companion for Android 8.0+ (API 26). It uses Kotlin 2.1, Compose Material 3, AndroidX Lifecycle, Room with KSP, Kotlin serialization and coroutines, OkHttp, and AndroidX Security Crypto. The release has no Firebase or Play Services dependency.

## Build and test

Install a JDK (17 recommended), Android SDK Platform 35, Build Tools 35.0.0 and platform-tools. Set `ANDROID_HOME` to the SDK or let Android Studio create `local.properties`. From this directory use the checked-in Gradle 8.11.1 wrapper. Use `gradlew.bat` on Windows.

```sh
./gradlew testDebugUnitTest lintDebug assembleDebug
./gradlew connectedDebugAndroidTest   # use a disposable emulator
./gradlew assembleRelease -PversionCode=2 -PversionName=0.1.1
```

Debug builds land in `app/build/outputs/apk/debug/`. The instrumentation suite seeds its own Room database with 30 accounts, uses an unreachable local address, and checks offline substring search, mail detail and reply. It does not send mail.

## Connect

1. Set up a user and accounts on Core. Enter the HTTPS origin, for example `https://homecore.example.ts.net` or `https://mail.example.org:8443`. The certificate must be trusted by Android. Use a TLS reverse proxy for an HTTP-only Core.
2. Sign in with a device name and grant notification permission. **Modules** controls private push, battery settings and sign-out. Android may defer network access during Doze. Reopen after reboot or force-stop.
3. Search for a substring such as `Holz`, tap the account selector to filter, or switch between Inbox and Archive. Swipe left to archive or restore and right to toggle read. Reply selects the receiving account. Sending and mutations require connectivity.

Core's login token is held in EncryptedSharedPreferences backed by Android Keystore. Room holds app-private, unencrypted mail data per login. Backups and device transfers are excluded. Sign-out clears local state and attempts server revocation, which requires connectivity. Revoke the device separately if offline.

The client caches returned summaries (up to 200 per server query), opened plain-text bodies (up to 400,000 characters), and live `mail.enriched` fields. Older messages can be fetched by searching online. The client cannot reconstruct missed enrichment events unless detail includes extraction. It displays SPF, DKIM and DMARC as verified only for accounts reporting all three as `pass`. The current account endpoint omits these checks.

The manifest supplies the active skin, scheme, and same-origin web module paths. Modules run with JavaScript and a secure HttpOnly session cookie, so install only trusted modules. Mail HTML is converted to text outside the WebView. A single foreground service connects to `/api/ws`. Core sends `mail.received` even during backfill, so that frame refreshes mail and supplies code context. Only an eligible `notify.push` alerts for mail. Approval creation alerts directly. Open links accept `homecore://mail/msg/{id}` and `homecore://approvals[/id]`. Resolving an approval requires an explicit action.

## Signing and releases

Keep a backed-up production keystore **outside this checkout**. Generate one once if needed.

```sh
keytool -genkeypair -keystore /private/homecore.jks -alias homecore -keyalg RSA -keysize 3072 -validity 10000
```

For a signed local build, supply `ANDROID_KEYSTORE_PATH` (absolute path), `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` and `ANDROID_KEY_PASSWORD` in the environment. The output is `app/build/outputs/apk/release/app-release.apk`. Without a path, Gradle produces `app-release-unsigned.apk`, which Android cannot install directly.

On the GitHub mirror configure these Actions secrets.

| Secret | Value |
| --- | --- |
| `ANDROID_KEYSTORE_BASE64` | Base64 of the keystore bytes, without line wraps |
| `ANDROID_KEYSTORE_PASSWORD` | Keystore password |
| `ANDROID_KEY_ALIAS` | Signing alias |
| `ANDROID_KEY_PASSWORD` | Private key password |

The Android release workflow runs tests and lint on Android pull requests and tags. A mirrored tag matching `android-v1.2.3` builds an APK with version name `1.2.3` and the workflow run number as version code. Use a new tag for each update, and keep the workflow run counter increasing. With all secrets configured, CI verifies the signature and creates a GitHub Release with `HomeCore-1.2.3.apk`. With none configured, it publishes an unsigned development prerelease. Partial signing configuration fails the job.

## Obtainium

Add the GitHub mirror repository URL as a GitHub source. Filter release tags with `^android-v[0-9]+\.[0-9]+\.[0-9]+$` and APK filenames with `^HomeCore-[0-9]+\.[0-9]+\.[0-9]+\.apk$`. Exclude prereleases. Allow Obtainium to install apps when Android prompts. Install the first signed build and keep the same package ID and signing key for future updates. A debug install has a different signature and must be removed before switching to production, which clears its local data.
