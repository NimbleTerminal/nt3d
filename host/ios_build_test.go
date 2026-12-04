// Copyright (c) 2026 Neomantra Corp.

package nt3dhost_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	nt3dhost "nimbleterminal.dev/nt3d/host"
)

// ResourceDir returns a non-empty directory path on every platform ("." outside
// an iOS .app bundle) so filepath.Join can resolve bundled files uniformly.
func TestResourceDirReturnsUsablePath(t *testing.T) {
	dir := nt3dhost.ResourceDir()
	if dir == "" {
		t.Fatal("ResourceDir returned empty string")
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("ResourceDir %q is not an existing directory: %v", dir, err)
	}
}

// Simulator and unsigned iphoneos builds ignore Signing.local.xcconfig files,
// while device builds without signing configuration fail with instructions on
// where Signing.local.xcconfig belongs and never print signing file contents.
func TestIOSBuildScriptSigningLookupRules(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test")
	}
	script, err := filepath.Abs(filepath.Join("ios", "build.sh"))
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	pkgDir := filepath.Join(tmp, "app")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Place a Signing.local.xcconfig in pkgDir with a sentinel token that must
	// never be copied into simulator projects or printed to output.
	const sentinel = "SENTINEL_NEVER_PRINT_98765"
	if err := os.WriteFile(filepath.Join(pkgDir, "Signing.local.xcconfig"), []byte("DEVELOPMENT_TEAM = "+sentinel+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	simOut := filepath.Join(tmp, "sim-out")
	cmd := exec.Command("sh", script, "--pkg", pkgDir, "--out", simOut, "iphonesimulator")
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(), "NT3D_IOS_SKIP_XCODEBUILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("simulator project generation failed: %v\n%s", err, out)
	}
	if strings.Contains(string(out), sentinel) {
		t.Fatal("build.sh printed signing file contents")
	}
	if _, err := os.Stat(filepath.Join(simOut, "project", "Signing.local.xcconfig")); !os.IsNotExist(err) {
		t.Fatalf("simulator build copied Signing.local.xcconfig (err=%v)", err)
	}

	// Remove the signing file and run a device build in an isolated directory
	// where no Signing.local.xcconfig exists anywhere in the search path.
	if err := os.Remove(filepath.Join(pkgDir, "Signing.local.xcconfig")); err != nil {
		t.Fatal(err)
	}
	// Copy ios/ template files to tmp/ios so $tmpl/Signing.local.xcconfig cannot
	// match a developer's local file in the working tree either.
	isolatedIOS := filepath.Join(tmp, "ios")
	if err := os.MkdirAll(isolatedIOS, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"build.sh", "HostApp.swift", "HostBridge.h", "Info.plist.tmpl"} {
		data, err := os.ReadFile(filepath.Join("ios", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(isolatedIOS, name), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	devOut := filepath.Join(tmp, "dev-out")
	devCmd := exec.Command("sh", filepath.Join(isolatedIOS, "build.sh"), "--pkg", pkgDir, "--out", devOut, "device")
	devCmd.Dir = tmp
	devCmd.Env = append(os.Environ(), "NT3D_IOS_SKIP_XCODEBUILD=1")
	devBytes, err := devCmd.CombinedOutput()
	if err == nil {
		t.Fatalf("device build without Signing.local.xcconfig succeeded unexpectedly:\n%s", devBytes)
	}
	if !strings.Contains(string(devBytes), "Signing.local.xcconfig") {
		t.Fatalf("device error did not name Signing.local.xcconfig:\n%s", devBytes)
	}
}

// build.sh forwards --tags and --goflags to prepare.sh, copies repeatable
// --resources directories via a pre-codesign build phase (failing clearly if a
// directory is missing), applies --plist-key entries, links --link archives and
// --framework names, and includes --xcconfig after the host's settings.
func TestIOSBuildScriptFlagsAndValidation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test")
	}
	script, err := filepath.Abs(filepath.Join("ios", "build.sh"))
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	pkgDir := filepath.Join(tmp, "app")
	res1 := filepath.Join(tmp, "res1")
	res2 := filepath.Join(tmp, "res2")
	for _, d := range []string{pkgDir, res1, res2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Missing --resources directory fails before Xcode runs.
	badRes := exec.Command("sh", script, "--pkg", pkgDir, "--resources", filepath.Join(tmp, "missing-dir"), "iphonesimulator")
	badRes.Env = append(os.Environ(), "NT3D_IOS_SKIP_XCODEBUILD=1")
	if out, err := badRes.CombinedOutput(); err == nil || !strings.Contains(string(out), "missing-dir") {
		t.Fatalf("missing --resources did not fail clearly: err=%v out=%s", err, out)
	}

	// Missing --link archive fails before Xcode runs.
	badLink := exec.Command("sh", script, "--pkg", pkgDir, "--link", filepath.Join(tmp, "missing.a"), "iphonesimulator")
	badLink.Env = append(os.Environ(), "NT3D_IOS_SKIP_XCODEBUILD=1")
	if out, err := badLink.CombinedOutput(); err == nil || !strings.Contains(string(out), "missing.a") {
		t.Fatalf("missing --link did not fail clearly: err=%v out=%s", err, out)
	}

	archivePath := filepath.Join(tmp, "libcamera_bridge.a")
	if err := os.WriteFile(archivePath, []byte("!<arch>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	extraXC := filepath.Join(tmp, "Extra.xcconfig")
	if err := os.WriteFile(extraXC, []byte("CUSTOM_SETTING = YES\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(tmp, "out")
	cmd := exec.Command("sh", script,
		"--pkg", pkgDir,
		"--out", outDir,
		"--tags", "customA",
		"--tags", "customB",
		"--goflags", "-trimpath",
		"--resources", res1,
		"--resources", res2,
		"--plist-key", "NSCameraUsageDescription=Camera feed for scene backdrop",
		"--plist-key", "UIFileSharingEnabled=true",
		"--link", archivePath,
		"--framework", "AVFoundation",
		"--framework", "CoreMedia",
		"--xcconfig", extraXC,
		"iphonesimulator",
	)
	cmd.Env = append(os.Environ(), "NT3D_IOS_SKIP_XCODEBUILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build.sh generation failed: %v\n%s", err, out)
	}

	proj := filepath.Join(outDir, "project")
	prepareBytes, err := os.ReadFile(filepath.Join(proj, "prepare.sh"))
	if err != nil {
		t.Fatal(err)
	}
	prepare := string(prepareBytes)
	if !strings.Contains(prepare, "customA,customB") || !strings.Contains(prepare, "-trimpath") {
		t.Fatalf("prepare.sh missing tags or goflags:\n%s", prepare)
	}

	copyBytes, err := os.ReadFile(filepath.Join(proj, "copy-resources.sh"))
	if err != nil {
		t.Fatalf("copy-resources.sh not generated: %v", err)
	}
	if !strings.Contains(string(copyBytes), res1) || !strings.Contains(string(copyBytes), res2) {
		t.Fatalf("copy-resources.sh missing resource dirs:\n%s", copyBytes)
	}

	plistBytes, err := os.ReadFile(filepath.Join(proj, "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	plist := string(plistBytes)
	if !strings.Contains(plist, "NSCameraUsageDescription") || !strings.Contains(plist, "Camera feed for scene backdrop") || !strings.Contains(plist, "UIFileSharingEnabled") {
		t.Fatalf("Info.plist missing --plist-key entries:\n%s", plist)
	}

	xcBytes, err := os.ReadFile(filepath.Join(proj, "App.xcconfig"))
	if err != nil {
		t.Fatal(err)
	}
	xc := string(xcBytes)
	if !strings.Contains(xc, archivePath) || !strings.Contains(xc, "-framework AVFoundation") || !strings.Contains(xc, "-framework CoreMedia") {
		t.Fatalf("App.xcconfig missing --link or --framework:\n%s", xc)
	}
	signingIdx := strings.Index(xc, "Signing.local.xcconfig")
	extraIdx := strings.Index(xc, extraXC)
	if extraIdx < 0 || extraIdx < signingIdx {
		t.Fatalf("App.xcconfig did not include %q after Signing.local.xcconfig:\n%s", extraXC, xc)
	}
}

// build.sh mirrors --resources (removing stale files on rebuild without
// touching non-resource bundle files), supports --clean, quotes multi-token
// --goflags safely with -trimpath enabled by default, strips symbols in Release,
// and removes any partial .app bundle if the build fails.
func TestIOSBuildScriptResourcesMirrorCleanQuotedGoflagsAndFailureCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test")
	}
	script, err := filepath.Abs(filepath.Join("ios", "build.sh"))
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	pkgDir := filepath.Join(tmp, "app")
	resDir := filepath.Join(tmp, "res")
	outDir := filepath.Join(tmp, "out")
	for _, d := range []string{pkgDir, resDir, outDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(resDir, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "stale.txt"), []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}

	genCmd := exec.Command("sh", script,
		"--pkg", pkgDir,
		"--name", "MirrorApp",
		"--out", outDir,
		"--goflags", "-ldflags='-X main.build=hello world'",
		"--resources", resDir,
		"iphonesimulator",
	)
	genCmd.Env = append(os.Environ(), "NT3D_IOS_SKIP_XCODEBUILD=1")
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("build.sh failed: %v\n%s", err, out)
	}

	proj := filepath.Join(outDir, "project")
	prepareBytes, err := os.ReadFile(filepath.Join(proj, "prepare.sh"))
	if err != nil {
		t.Fatal(err)
	}
	prepare := string(prepareBytes)
	if !strings.Contains(prepare, "-trimpath") {
		t.Fatalf("prepare.sh did not pass -trimpath by default:\n%s", prepare)
	}
	if !strings.Contains(prepare, "'-ldflags=-X main.build=hello world'") {
		t.Fatalf("prepare.sh did not preserve quoted --goflags token:\n%s", prepare)
	}

	xcBytes, err := os.ReadFile(filepath.Join(proj, "App.xcconfig"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(xcBytes), "STRIP_INSTALLED_PRODUCT = YES") {
		t.Fatalf("App.xcconfig missing Release symbol strip settings:\n%s", xcBytes)
	}

	// Execute copy-resources.sh against a simulated .app directory with an Info.plist.
	bundleDir := filepath.Join(outDir, "MirrorApp.app")
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "Info.plist"), []byte("<plist/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	copyScript := filepath.Join(proj, "copy-resources.sh")
	runCopy := func() {
		t.Helper()
		c := exec.Command("sh", copyScript)
		c.Env = append(os.Environ(),
			"SRCROOT="+proj,
			"TARGET_BUILD_DIR="+outDir,
			"UNLOCALIZED_RESOURCES_FOLDER_PATH=MirrorApp.app",
		)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("copy-resources.sh failed: %v\n%s", err, out)
		}
	}
	runCopy()
	if _, err := os.Stat(filepath.Join(bundleDir, "stale.txt")); err != nil {
		t.Fatalf("stale.txt was not copied initially: %v", err)
	}

	// Remove stale.txt from source resDir and re-run copy-resources.sh:
	// stale.txt must be removed from MirrorApp.app while Info.plist and keep.txt remain!
	if err := os.Remove(filepath.Join(resDir, "stale.txt")); err != nil {
		t.Fatal(err)
	}
	runCopy()
	if _, err := os.Stat(filepath.Join(bundleDir, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("removed resource stale.txt remained in reused .app bundle (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(bundleDir, "keep.txt")); err != nil {
		t.Fatalf("keep.txt missing after mirror sync: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bundleDir, "Info.plist")); err != nil {
		t.Fatalf("Info.plist removed by resource mirror sync: %v", err)
	}

	// --clean removes existing MirrorApp.app.
	cleanCmd := exec.Command("sh", script, "--clean", "--pkg", pkgDir, "--name", "MirrorApp", "--out", outDir, "iphonesimulator")
	cleanCmd.Env = append(os.Environ(), "NT3D_IOS_SKIP_XCODEBUILD=1")
	if out, err := cleanCmd.CombinedOutput(); err != nil {
		t.Fatalf("build.sh --clean failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(bundleDir); !os.IsNotExist(err) {
		t.Fatalf("--clean left old .app bundle behind (err=%v)", err)
	}

	// A failing xcodebuild must delete any partial $out/$name.app so stale binaries never linger.
	fakeBin := filepath.Join(tmp, "fakebin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeXcodebuild := "#!/bin/sh\nmkdir -p \"" + bundleDir + "\"\ntouch \"" + filepath.Join(bundleDir, "partial") + "\"\nexit 1\n"
	if err := os.WriteFile(filepath.Join(fakeBin, "xcodebuild"), []byte(fakeXcodebuild), 0o755); err != nil {
		t.Fatal(err)
	}
	failCmd := exec.Command("sh", script, "--pkg", pkgDir, "--name", "MirrorApp", "--out", outDir, "iphonesimulator")
	failCmd.Env = append(os.Environ(), "PATH="+fakeBin+":"+os.Getenv("PATH"))
	if _, err := failCmd.CombinedOutput(); err == nil {
		t.Fatal("expected build.sh with failing xcodebuild to return non-zero")
	}
	if _, err := os.Stat(bundleDir); !os.IsNotExist(err) {
		t.Fatalf("failed build left partial %s behind (err=%v)", bundleDir, err)
	}
}

// sim.py supports --no-open to suppress launching GUI Simulator/DeviceHub apps
// and propagates non-zero process exit codes under --console.
func TestIOSSimPyNoOpenAndExitPropagation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script test")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	simPy, err := filepath.Abs(filepath.Join("ios", "sim.py"))
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	appBundle := filepath.Join(tmp, "Test.app")
	if err := os.MkdirAll(appBundle, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>MinimumOSVersion</key><string>18.0</string>
<key>CFBundleIdentifier</key><string>dev.nimbleterminal.test</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(appBundle, "Info.plist"), []byte(plist), 0o600); err != nil {
		t.Fatal(err)
	}

	fakeBin := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	openMarker := filepath.Join(tmp, "opened")
	if err := os.WriteFile(filepath.Join(fakeBin, "open"), []byte("#!/bin/sh\ntouch \""+openMarker+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeXcrun := `#!/bin/sh
if [ "$2" = "list" ]; then
  printf '{"devices":{"com.apple.CoreSimulator.SimRuntime.iOS-18-0":[{"udid":"SIM-1","name":"iPad Pro","state":"Booted"}]}}\n'
  exit 0
fi
if [ "$2" = "launch" ]; then
  exit "${FAKE_LAUNCH_EXIT:-0}"
fi
exit 0
`
	if err := os.WriteFile(filepath.Join(fakeBin, "xcrun"), []byte(fakeXcrun), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. --no-open launches without invoking open(1).
	cmdNoOpen := exec.Command("python3", simPy, "--app", appBundle, "--no-open")
	cmdNoOpen.Env = append(os.Environ(), "PATH="+fakeBin+":"+os.Getenv("PATH"))
	if out, err := cmdNoOpen.CombinedOutput(); err != nil {
		t.Fatalf("sim.py --no-open failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(openMarker); !os.IsNotExist(err) {
		t.Fatal("sim.py --no-open still invoked open(1)")
	}

	// 2. --console propagates non-zero exit code from simctl launch.
	cmdFail := exec.Command("python3", simPy, "--app", appBundle, "--console")
	cmdFail.Env = append(os.Environ(), "PATH="+fakeBin+":"+os.Getenv("PATH"), "FAKE_LAUNCH_EXIT=7")
	if _, err := cmdFail.CombinedOutput(); err == nil {
		t.Fatal("expected sim.py --console to exit non-zero when launched app fails")
	}
}
