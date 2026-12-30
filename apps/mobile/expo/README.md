# Worky for Android and iPhone

The Expo SDK 54 app uses React Native 0.81 and TypeScript. Both platforms render native views. The terminal uses the xterm headless parser and renders text with React Native. It supports ANSI foreground and background colors, bold, italic and underline. Mouse input and a movable cursor are unsupported.

## Run from the repository checkout

Use Node 22.19 or later. Run these commands in `apps/mobile/expo`. This app uses a separate npm lockfile to keep native build dependencies out of the desktop and server installation.

```sh
npm ci
npm run typecheck
npm test
npm run bundle
```

The last command exports the Android and iOS Hermes bundles. It does not produce an APK or an IPA. For the PC bridge, follow the [desktop pairing guide](../README.md#갤럭시와-iphone-연결). The sample conversations work without a PC. Real pairing and dictation require a native Worky build. Expo Go lacks the Worky bridge and speech module.

### Android

Use JDK 17 or 21, Android SDK 36, Build Tools 36.0.0, NDK 27.1.12297006 and the Android SDK's CMake tools. Configure `ANDROID_HOME` and `JAVA_HOME`, connect an Android 9+ phone with USB debugging enabled or start an emulator, then run `npm run android`. For a standalone local test build, use `npm run android -- --variant release`. Set up production signing separately before distributing builds.

The app ID is `dev.sirin.worky`. To replace an older Worky APK in place, use its signing key. If the signing key differs, revoke the old registration on the PC before uninstalling the old app. Uninstalling removes the local registration. USB development mode accepts `http://127.0.0.1:7463` after `adb reverse tcp:7463 tcp:7463`. Other manual connections require HTTPS.

### iOS

On macOS, install Xcode and CocoaPods. Run `npm run ios` to build for an iOS 17+ simulator. For a device, set `APPLE_TEAM_ID` to the team on your Apple developer account before prebuild, configure signing for both targets and run `npm run ios -- --device`. The app and widget must share the same App Group. If changing the bundle ID, change the application group, background refresh identifier and widget App Group in `targets/widget/Info.plist` together. Background refresh timing is controlled by iOS.

## Native integration

- `prepare.cjs` runs at install and before prebuild. It copies only `modules/worky/ios/shared/WorkStatus.swift` into the WidgetKit target. Run `node prepare.cjs` after changing this model. Edit the Java, Kotlin and Swift sources in `modules/worky` and the widget in `targets/widget`. Expo generates the platform projects.
- The native module keeps the PC token in Android Keystore-backed storage or the iOS Keychain. QR profiles check the paired certificate on direct and relay routes. JavaScript only supplies the one-time pairing code and subsequent operation data.
- The notification setting is opt-in. Android monitors active tasks with a foreground service. iOS uses ActivityKit, WidgetKit and scheduled refresh. Home-screen widgets show task counts.
- `src/protocol.ts` owns the request lifecycle. The pairing, draft, demo and terminal helpers live in `src/core`. The PC bridge runs independently of Expo.
- For a device smoke test, pair via a new QR code, reopen the app, switch threads during a sync, resume an ended conversation, send a follow-up, review an approval and verify that revoking the registration on the desktop returns the phone to pairing. Also check keyboard layout, speech, photo selection, widgets, notifications and network handoff. Use a disposable checkout for Git and PTY actions.

## iOS profile tests on macOS

Run from this directory with Xcode installed.

```sh
mkdir -p .expo
xcrun --sdk macosx swiftc -parse-as-library modules/worky/ios/shared/Profile.swift test/Profiles.swift -o .expo/check-profiles
.expo/check-profiles
```
