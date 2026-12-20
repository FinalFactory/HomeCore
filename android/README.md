# HomeCore for Android

Native portrait companion for Android 8.0+ (API 26). It uses Kotlin 2.1, Compose Material 3, AndroidX Lifecycle, Room with KSP, Kotlin serialization and coroutines, OkHttp, and AndroidX Security Crypto. The release has no Firebase or Play Services dependency.

## Build and test

Install a JDK (17 recommended), Android SDK Platform 35, Build Tools 35.0.0 and platform-tools. Set `ANDROID_HOME` to the SDK or let Android Studio create `local.properties`. From this directory use the checked-in Gradle 8.11.1 wrapper. Use `gradlew.bat` on Windows.

```sh
./gradlew testDebugUnitTest lintDebug assembleDebug
./gradlew connectedDebugAndroidTest   # use a disposable emulator
./gradlew assembleRelease -PversionName=0.1.1
```

Debug builds land in `app/build/outputs/apk/debug/`. The instrumentation suite seeds its own Room database with 30 accounts, uses an unreachable local address, and checks offline substring search, mail detail and reply. It does not send mail.

## Connect

1. Set up a user and accounts on Core. Enter the HTTPS origin, for example `https://homecore.example.ts.net` or `https://mail.example.org:8443`. HTTPS trusts Android system roots and user-installed CAs, including private LAN roots. Only install CAs you trust. Use a TLS reverse proxy for an HTTP-only Core.
2. For passkeys, open **Settings → Account & Security → Pair mobile device** in the web app. Enter the eight-character code or paste or open the `homecore-pair://` link. Verify the server address and device name, then tap **Pair device**. Password login remains available.
3. Grant notification permission. **Modules** shows connection status, web modules, settings, private push, battery settings and sign-out. Android may defer network access during Doze. Push restarts after reboot or an app update when enabled and signed in. Reopen after force-stop.
4. Search for a substring such as `Holz`, filter by account, or select Inbox, Starred, Sent, Archive, Trash or All mail. Pull down to refresh. Swipe left to archive or restore and right to toggle read. Reply and Reply all select the receiving account. Forward includes quoted text only. Sending and mutations require connectivity.

Core's login token is held in EncryptedSharedPreferences backed by Android Keystore. Room holds app-private, unencrypted mail data per login. Backups and device transfers are excluded. Sign-out clears local state and attempts server revocation, which requires connectivity. Revoke the device separately if offline.

The client caches returned summaries (up to 200 per server query), opened plain-text and sanitized HTML bodies, attachment metadata and live `mail.enriched` fields. Older messages can be fetched by searching online. Opening a message refreshes its saved enrichment, provider and message-specific SPF, DKIM and DMARC results. Room migrates the version 2 cache in place.

The manifest supplies the active skin, scheme and same-origin module paths. Modules run with JavaScript and a secure HttpOnly session cookie, so install only trusted modules. The separate HTML mail reader uses a jsoup allowlist and disables scripts, networking, file access and navigation. Switch to **Plain** to read the text version. Tapping an attachment downloads it to private cache (up to 50 MiB) and grants temporary read access to the chosen app.

A single foreground service connects to `/api/ws`. Core sends `mail.received` even during backfill, so that frame refreshes mail and supplies code context. Only an eligible `notify.push` alerts for mail. Approval creation alerts directly. Open links accept `homecore://mail/msg/{id}`, `homecore://calendar/event/{id}` and `homecore://approvals[/id]`. On an unlocked device, notification buttons can mark read, archive, copy a verification code, approve or reject. Opening an approval leaves the decision pending.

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

The Android release workflow runs tests and lint on Android pull requests and tags. A mirrored tag such as `android-v1.2.3` builds version `1.2.3` with code `10203` (`major * 10000 + minor * 100 + patch`). Minor and patch must each be 0–99. Choose a version above every previously distributed code, including older run numbers. All four signing secrets are required. CI verifies the signature before publishing `HomeCore-1.2.3.apk`.

## Obtainium

Add the GitHub mirror repository URL as a GitHub source. Filter release tags with `^android-v[0-9]+\.[0-9]+\.[0-9]+$` and APK filenames with `^HomeCore-[0-9]+\.[0-9]+\.[0-9]+\.apk$`. For Obtainium’s version extraction regex use `^android-v([0-9]+\.[0-9]+\.[0-9]+)$` with capture group 1. Exclude prereleases. Allow Obtainium to install apps when Android prompts. Install the first signed build and keep the same package ID and signing key for future updates. A debug install has a different signature and must be removed before switching to production, which clears its local data.
