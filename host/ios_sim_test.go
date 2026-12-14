// Copyright (c) 2026 Neomantra Corp.

package nt3dhost_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// findIPadSimulator returns the UDID of an available iPad simulator running
// iOS 18 or newer, or "" when Xcode or CoreSimulator is unavailable.
func findIPadSimulator() (string, error) {
	if runtime.GOOS != "darwin" {
		return "", nil
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		return "", nil
	}
	out, err := exec.Command("xcrun", "simctl", "list", "devices", "available", "--json").CombinedOutput()
	if err != nil {
		return "", err
	}
	idx := strings.IndexByte(string(out), '{')
	if idx < 0 {
		return "", os.ErrNotExist
	}
	var listing struct {
		Devices map[string][]struct {
			UDID        string `json:"udid"`
			Name        string `json:"name"`
			State       string `json:"state"`
			IsAvailable bool   `json:"isAvailable"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(out[idx:], &listing); err != nil {
		return "", err
	}
	requested := os.Getenv("IOS_SIM_UDID")
	var fallback string
	for rt, devs := range listing.Devices {
		if !strings.Contains(rt, ".iOS-") {
			continue
		}
		for _, d := range devs {
			if !d.IsAvailable {
				continue
			}
			if requested != "" {
				if d.UDID == requested || d.Name == requested {
					return d.UDID, nil
				}
				continue
			}
			if !strings.Contains(d.Name, "iPad") {
				continue
			}
			if d.State == "Booted" {
				return d.UDID, nil
			}
			if fallback == "" || strings.Contains(d.Name, "Pro") {
				fallback = d.UDID
			}
		}
	}
	return fallback, nil
}

func skipIOSSimulatorInCI() bool {
	return os.Getenv("CI") != "" && os.Getenv("NT3D_IOS_SIM_TEST") != "required"
}

func requireIPadSimulator(t *testing.T) string {
	t.Helper()
	if skipIOSSimulatorInCI() {
		t.Skip("skipping iOS Simulator runtime test in CI (set NT3D_IOS_SIM_TEST=required to run; task check-ios covers SDK vet, c-archive, and swiftc linking)")
	}
	required := os.Getenv("NT3D_IOS_SIM_TEST") == "required"
	udid, err := findIPadSimulator()
	if err != nil || udid == "" {
		if required {
			t.Fatalf("no iPad simulator available (err=%v); set NT3D_IOS_SIM_TEST=required outside sandbox", err)
		}
		t.Skipf("no iPad simulator available (err=%v); set NT3D_IOS_SIM_TEST=required outside sandbox", err)
	}
	return udid
}

// CI skips booting CoreSimulator during go test unless NT3D_IOS_SIM_TEST=required
// opts in explicitly (task check-ios covers iphoneos SDK vet and linking in CI).
func TestIOSSimulatorGateSkipsInCIUnlessRequired(t *testing.T) {
	t.Setenv("CI", "true")
	t.Setenv("NT3D_IOS_SIM_TEST", "")
	if !skipIOSSimulatorInCI() {
		t.Fatal("expected iOS Simulator tests to skip when CI=true and NT3D_IOS_SIM_TEST is unset")
	}

	t.Setenv("NT3D_IOS_SIM_TEST", "required")
	if skipIOSSimulatorInCI() {
		t.Fatal("expected NT3D_IOS_SIM_TEST=required to override CI skip")
	}

	t.Setenv("CI", "")
	t.Setenv("NT3D_IOS_SIM_TEST", "")
	if skipIOSSimulatorInCI() {
		t.Fatal("expected local runs with CI unset not to skip via CI gate")
	}
}

// A failed iOS start — whether from Setup returning an error, ShowFailure
// called without Run, or ShowFailure called inside a running frame — lays out
// the failure banner at a non-zero height bounded to half the view and exposes
// its text on screen in the simulator's accessibility tree; a second Run after
// a failure clears the old host failure and draws frames again.
//
// Needs Xcode and CoreSimulator; skipped in CI or where unavailable unless
// NT3D_IOS_SIM_TEST=required.
func TestIOSSimulatorFailureBannerShowsText(t *testing.T) {
	udid := requireIPadSimulator(t)

	hostDir, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	appSrc := filepath.Join(tmp, "bannertest")
	if err := os.MkdirAll(appSrc, 0o755); err != nil {
		t.Fatal(err)
	}

	hostModBytes, err := os.ReadFile(filepath.Join(hostDir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	var extraReplaces strings.Builder
	for _, line := range strings.Split(string(hostModBytes), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "replace ") {
			extraReplaces.WriteString(line + "\n")
		}
	}

	goMod := "module example.com/bannertest\n\ngo 1.26.8\n\nrequire (\n\tgithub.com/gogpu/gputypes v0.9.2\n\tgithub.com/gogpu/wgpu v0.35.7\n\tnimbleterminal.dev/nt3d/host v0.0.0\n)\n\nreplace nimbleterminal.dev/nt3d/host => " + hostDir + "\n" + extraReplaces.String()
	if err := os.WriteFile(filepath.Join(appSrc, "go.mod"), []byte(goMod), 0o600); err != nil {
		t.Fatal(err)
	}
	if hostSum, err := os.ReadFile(filepath.Join(hostDir, "go.sum")); err == nil {
		_ = os.WriteFile(filepath.Join(appSrc, "go.sum"), hostSum, 0o600)
	}

	mainGo := `package main

import (
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dhost "nimbleterminal.dev/nt3d/host"
)

func main() {
	mode := flag.String("mode", "setup-fail", "failure mode")
	flag.Parse()

	switch *mode {
	case "setup-fail":
		_ = nt3dhost.Run(nt3dhost.App{
			Setup: func(h *nt3dhost.Host) error {
				return errors.New("intentional setup failure: missing required scene archive")
			},
		}, nt3dhost.Options{Title: "Banner Test"})
	case "huge-fail":
		var b strings.Builder
		for i := range 120 {
			fmt.Fprintf(&b, "line %03d: missing required scene archive chunk\n", i)
		}
		nt3dhost.ShowFailure(b.String())
	case "pre-run":
		nt3dhost.ShowFailure("pre-run failure: data directory missing")
	case "second-run":
		// First Run fails; second Run clears the host failure, draws frames,
		// and calls ShowFailure from inside a running frame.
		_ = nt3dhost.Run(nt3dhost.App{
			Setup: func(h *nt3dhost.Host) error {
				return fmt.Errorf("%w: simulated loss", nt3dhost.ErrDeviceLost)
			},
		}, nt3dhost.Options{Title: "First Run"})

		frames := 0
		_ = nt3dhost.Run(nt3dhost.App{
			Frame: func(f *nt3dhost.Frame) error {
				pass, err := f.Encoder.BeginRenderPass(&wgpu.RenderPassDescriptor{
					ColorAttachments: []wgpu.RenderPassColorAttachment{{
						View:       f.Target,
						LoadOp:     gputypes.LoadOpClear,
						StoreOp:    gputypes.StoreOpStore,
						ClearValue: gputypes.Color{R: 0.1, G: 0.2, B: 0.3, A: 1},
					}},
				})
				if err != nil {
					return err
				}
				if err := pass.End(); err != nil {
					return err
				}
				frames++
				if frames == 3 {
					nt3dhost.ShowFailure("in-frame banner after second run")
				}
				return nil
			},
		}, nt3dhost.Options{Title: "Second Run"})
	case "metrics-rotate":
		var (
			hiddenCount  int
			shownCount   int
			afterReturn  bool
			returnStepMs = -1.0
			lastSummary  string
		)
		_ = nt3dhost.Run(nt3dhost.App{
			Event: func(e nt3dhost.Event) {
				switch e.Type {
				case nt3dhost.Hidden:
					hiddenCount++
				case nt3dhost.Shown:
					shownCount++
					afterReturn = true
				}
			},
			Frame: func(f *nt3dhost.Frame) error {
				pass, err := f.Encoder.BeginRenderPass(&wgpu.RenderPassDescriptor{
					ColorAttachments: []wgpu.RenderPassColorAttachment{{
						View:       f.Target,
						LoadOp:     gputypes.LoadOpClear,
						StoreOp:    gputypes.StoreOpStore,
						ClearValue: gputypes.Color{R: 0.05, G: 0.1, B: 0.2, A: 1},
					}},
				})
				if err != nil {
					return err
				}
				if err := pass.End(); err != nil {
					return err
				}
				if afterReturn {
					afterReturn = false
					returnStepMs = float64(f.Step.Microseconds()) / 1000.0
				}
				orient := "portrait"
				if f.Size.Width > f.Size.Height {
					orient = "landscape"
				}
				summary := fmt.Sprintf("orient=%s size=%dx%d top=%.0f right=%.0f bottom=%.0f left=%.0f hidden=%d shown=%d returnStepMs=%.1f",
					orient, f.Size.Width, f.Size.Height, f.Insets.Top, f.Insets.Right, f.Insets.Bottom, f.Insets.Left, hiddenCount, shownCount, returnStepMs)
				if summary != lastSummary {
					lastSummary = summary
					nt3dhost.ShowFailure(summary)
				}
				return nil
			},
		}, nt3dhost.Options{Title: "Metrics Rotate"})
	}
}
`
	if err := os.WriteFile(filepath.Join(appSrc, "main.go"), []byte(mainGo), 0o600); err != nil {
		t.Fatal(err)
	}

	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = appSrc
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy: %v\n%s", err, out)
	}

	appOut := filepath.Join(tmp, "out")
	bundleID := "dev.nimbleterminal.nt3d.bannertest"
	buildCmd := exec.Command("sh", filepath.Join(hostDir, "ios", "build.sh"),
		"--pkg", appSrc,
		"--name", "NT3DBannerTest",
		"--bundle-id", bundleID,
		"--out", appOut,
		"iphonesimulator",
	)
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build.sh failed: %v\n%s", err, out)
	}

	if out, err := exec.Command("xcrun", "simctl", "bootstatus", udid, "-b").CombinedOutput(); err != nil {
		t.Fatalf("bootstatus %s: %v\n%s", udid, err, out)
	}
	appBundle := filepath.Join(appOut, "NT3DBannerTest.app")
	if out, err := exec.Command("xcrun", "simctl", "install", udid, appBundle).CombinedOutput(); err != nil {
		t.Fatalf("simctl install: %v\n%s", err, out)
	}
	defer func() {
		_ = exec.Command("xcrun", "simctl", "uninstall", udid, bundleID).Run()
	}()

	uiDir := filepath.Join(tmp, "uitest")
	schemeDir := filepath.Join(uiDir, "BannerUITests.xcodeproj", "xcshareddata", "xcschemes")
	if err := os.MkdirAll(schemeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	uiSwift := `import XCTest

final class BannerUITests: XCTestCase {
    private let bundleID = "dev.nimbleterminal.nt3d.bannertest"

    private func assertBanner(in app: XCUIApplication, contains expected: String) -> XCUIElement {
        let banner = app.otherElements["nt3dhost-failure"].exists ? app.otherElements["nt3dhost-failure"] : app.textViews["nt3dhost-failure"]
        let byID = app.descendants(matching: .any)["nt3dhost-failure"]
        XCTAssertTrue(byID.waitForExistence(timeout: 10), "failure banner element not found in accessibility tree")
        let value = (byID.value as? String) ?? byID.label
        XCTAssertTrue(value.contains(expected) || byID.label.contains(expected), "banner text \(value) / \(byID.label) missing \(expected)")
        XCTAssertGreaterThan(byID.frame.height, 20, "failure banner laid out at zero height: \(byID.frame)")
        XCTAssertLessThanOrEqual(byID.frame.height, app.windows.firstMatch.frame.height * 0.5 + 1)
        _ = banner
        return byID
    }

    func testSetupFailureBannerShowsTextOnScreen() {
        let app = XCUIApplication(bundleIdentifier: bundleID)
        app.launchArguments = ["--", "-mode", "setup-fail"]
        app.launch()
        defer { app.terminate() }

        let banner = assertBanner(in: app, contains: "missing required scene archive")
        XCTAssertLessThan(banner.frame.height, app.windows.firstMatch.frame.height * 0.25)
    }

    func testHugeFailureCapsHeightAtHalfView() {
        let app = XCUIApplication(bundleIdentifier: bundleID)
        app.launchArguments = ["--", "-mode", "huge-fail"]
        app.launch()
        defer { app.terminate() }

        let banner = assertBanner(in: app, contains: "line 000: missing required scene archive chunk")
        let halfH = floor(app.windows.firstMatch.frame.height * 0.5)
        XCTAssertEqual(banner.frame.height, halfH, accuracy: 2.0)
    }

    func testPreRunFailureWithoutRunShowsBanner() {
        let app = XCUIApplication(bundleIdentifier: bundleID)
        app.launchArguments = ["--", "-mode", "pre-run"]
        app.launch()
        defer { app.terminate() }

        _ = assertBanner(in: app, contains: "pre-run failure: data directory missing")
    }

    func testSecondRunRecoveryAndInFrameShowFailure() {
        let app = XCUIApplication(bundleIdentifier: bundleID)
        app.launchArguments = ["--", "-mode", "second-run"]
        app.launch()
        defer { app.terminate() }

        _ = assertBanner(in: app, contains: "in-frame banner after second run")
    }

    func testLandscapeInsetsRotationAndBackgroundReturn() {
        let device = XCUIDevice.shared
        device.orientation = .landscapeLeft
        defer { device.orientation = .portrait }

        let app = XCUIApplication(bundleIdentifier: bundleID)
        app.launchArguments = ["--", "-mode", "metrics-rotate"]
        app.launch()
        defer { app.terminate() }

        let byID = app.descendants(matching: .any)["nt3dhost-failure"]
        XCTAssertTrue(byID.waitForExistence(timeout: 10))

        // Wait for landscape layout to settle and check occlusion-cleared insets.
        let landPred = NSPredicate(format: "label CONTAINS %@", "orient=landscape")
        expectation(for: landPred, evaluatedWith: byID)
        waitForExpectations(timeout: 10)
        let landText = byID.label
        // Extract top= and bottom= from summary and verify status bar + grabber clearance.
        func number(after prefix: String, in text: String) -> Double {
            guard let range = text.range(of: prefix) else { return -1 }
            let rest = text[range.upperBound...]
            let token = rest.prefix { $0 == "-" || $0 == "." || $0.isNumber }
            return Double(token) ?? -1
        }
        XCTAssertGreaterThanOrEqual(number(after: "top=", in: landText), 20, "landscape top inset did not clear status bar: \(landText)")
        XCTAssertLessThan(number(after: "top=", in: landText), 400, "landscape top inset inflated: \(landText)")
        XCTAssertGreaterThanOrEqual(number(after: "bottom=", in: landText), 18, "landscape bottom inset did not clear grabber/home bar: \(landText)")
        XCTAssertLessThan(number(after: "bottom=", in: landText), 400, "landscape bottom inset inflated: \(landText)")
        let landLeft = number(after: "left=", in: landText)
        let landRight = number(after: "right=", in: landText)
        XCTAssertLessThan(landLeft, 100, "landscape left inset inflated: \(landText)")
        XCTAssertLessThan(landRight, 100, "landscape right inset inflated: \(landText)")
        XCTAssertEqual(min(landLeft, landRight), 0, "unobstructed side edge added layoutMargins: \(landText)")

        // Rotate to landscapeRight and verify insets stay bounded and clear top/bottom chrome.
        device.orientation = .landscapeRight
        Thread.sleep(forTimeInterval: 0.5)
        let lrText = byID.label
        XCTAssertGreaterThanOrEqual(number(after: "top=", in: lrText), 20, "landscapeRight top inset did not clear status bar: \(lrText)")
        XCTAssertLessThan(number(after: "top=", in: lrText), 400, "landscapeRight top inset inflated: \(lrText)")
        XCTAssertGreaterThanOrEqual(number(after: "bottom=", in: lrText), 18, "landscapeRight bottom inset did not clear grabber/home bar: \(lrText)")
        XCTAssertLessThan(number(after: "bottom=", in: lrText), 400, "landscapeRight bottom inset inflated: \(lrText)")
        XCTAssertLessThan(number(after: "left=", in: lrText), 400, "landscapeRight left inset inflated: \(lrText)")
        XCTAssertLessThan(number(after: "right=", in: lrText), 400, "landscapeRight right inset inflated: \(lrText)")

        // Rotate to portraitUpsideDown and portrait, checking every edge stays bounded.
        device.orientation = .portraitUpsideDown
        let pudPred = NSPredicate(format: "label CONTAINS %@", "orient=portrait")
        expectation(for: pudPred, evaluatedWith: byID)
        waitForExpectations(timeout: 10)
        let pudText = byID.label
        XCTAssertGreaterThanOrEqual(number(after: "top=", in: pudText), 20, "portraitUpsideDown top inset did not clear status bar: \(pudText)")
        XCTAssertLessThan(number(after: "bottom=", in: pudText), 400, "portraitUpsideDown bottom inset inflated: \(pudText)")

        device.orientation = .portrait
        let portPred = NSPredicate(format: "label CONTAINS %@", "orient=portrait")
        expectation(for: portPred, evaluatedWith: byID)
        waitForExpectations(timeout: 10)
        let portText = byID.label
        XCTAssertGreaterThanOrEqual(number(after: "top=", in: portText), 20, "portrait top inset did not clear status bar: \(portText)")

        // Background via Home button and reactivate; verify zero return Step.
        device.press(.home)
        Thread.sleep(forTimeInterval: 0.5)
        app.activate()
        let returnPred = NSPredicate(format: "label CONTAINS %@", "hidden=1 shown=1 returnStepMs=0.0")
        expectation(for: returnPred, evaluatedWith: byID)
        waitForExpectations(timeout: 10)
    }
}
`
	if err := os.WriteFile(filepath.Join(uiDir, "BannerUITests.swift"), []byte(uiSwift), 0o600); err != nil {
		t.Fatal(err)
	}

	testPlist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>en</string>
	<key>CFBundleExecutable</key>
	<string>$(EXECUTABLE_NAME)</string>
	<key>CFBundleIdentifier</key>
	<string>$(PRODUCT_BUNDLE_IDENTIFIER)</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleName</key>
	<string>$(PRODUCT_NAME)</string>
	<key>CFBundlePackageType</key>
	<string>BNDL</string>
	<key>CFBundleShortVersionString</key>
	<string>1.0</string>
	<key>CFBundleVersion</key>
	<string>1</string>
</dict>
</plist>
`
	if err := os.WriteFile(filepath.Join(uiDir, "Info.plist"), []byte(testPlist), 0o600); err != nil {
		t.Fatal(err)
	}

	xcconfig := `SDKROOT = iphoneos
SUPPORTED_PLATFORMS = iphoneos iphonesimulator
IPHONEOS_DEPLOYMENT_TARGET = 18.0
TARGETED_DEVICE_FAMILY = 1,2
ARCHS = arm64
ALWAYS_SEARCH_USER_PATHS = NO
SWIFT_ENABLE_EXPLICIT_MODULES = NO
SWIFT_VERSION = 5.0
PRODUCT_NAME = BannerUITests
PRODUCT_BUNDLE_IDENTIFIER = dev.nimbleterminal.nt3d.bannertest.uitests
INFOPLIST_FILE = Info.plist
CODE_SIGN_STYLE = Automatic
`
	if err := os.WriteFile(filepath.Join(uiDir, "Test.xcconfig"), []byte(xcconfig), 0o600); err != nil {
		t.Fatal(err)
	}

	pbxproj := `// !$*UTF8*$!
{
	archiveVersion = 1;
	classes = {};
	objectVersion = 56;
	objects = {
		100000000000000000000001 = {
			isa = PBXProject;
			buildConfigurationList = 100000000000000000000010;
			compatibilityVersion = "Xcode 14.0";
			developmentRegion = en;
			knownRegions = (en, Base);
			mainGroup = 100000000000000000000002;
			productRefGroup = 100000000000000000000003;
			projectDirPath = "";
			projectRoot = "";
			targets = (100000000000000000000004);
		};
		100000000000000000000002 = {
			isa = PBXGroup;
			children = (
				100000000000000000000005,
				100000000000000000000006,
				100000000000000000000007,
				100000000000000000000003,
			);
			sourceTree = "<group>";
		};
		100000000000000000000003 = {
			isa = PBXGroup;
			children = (100000000000000000000008);
			name = Products;
			sourceTree = "<group>";
		};
		100000000000000000000004 = {
			isa = PBXNativeTarget;
			buildConfigurationList = 100000000000000000000011;
			buildPhases = (100000000000000000000009);
			buildRules = ();
			dependencies = ();
			name = BannerUITests;
			productName = BannerUITests;
			productReference = 100000000000000000000008;
			productType = "com.apple.product-type.bundle.ui-testing";
		};
		100000000000000000000005 = {isa = PBXFileReference; lastKnownFileType = sourcecode.swift; path = BannerUITests.swift; sourceTree = "<group>";};
		100000000000000000000006 = {isa = PBXFileReference; lastKnownFileType = text.plist.xml; path = Info.plist; sourceTree = "<group>";};
		100000000000000000000007 = {isa = PBXFileReference; lastKnownFileType = text.xcconfig; path = Test.xcconfig; sourceTree = "<group>";};
		100000000000000000000008 = {isa = PBXFileReference; explicitFileType = wrapper.cfbundle; includeInIndex = 0; path = BannerUITests.xctest; sourceTree = BUILT_PRODUCTS_DIR;};
		100000000000000000000009 = {
			isa = PBXSourcesBuildPhase;
			buildActionMask = 2147483647;
			files = (10000000000000000000000A);
			runOnlyForDeploymentPostprocessing = 0;
		};
		10000000000000000000000A = {isa = PBXBuildFile; fileRef = 100000000000000000000005;};
		100000000000000000000010 = {isa = XCConfigurationList; buildConfigurations = (100000000000000000000012); defaultConfigurationIsVisible = 0; defaultConfigurationName = Release;};
		100000000000000000000011 = {isa = XCConfigurationList; buildConfigurations = (100000000000000000000013); defaultConfigurationIsVisible = 0; defaultConfigurationName = Release;};
		100000000000000000000012 = {isa = XCBuildConfiguration; buildSettings = { SDKROOT = iphoneos; }; name = Release;};
		100000000000000000000013 = {isa = XCBuildConfiguration; baseConfigurationReference = 100000000000000000000007; buildSettings = {}; name = Release;};
	};
	rootObject = 100000000000000000000001;
}
`
	if err := os.WriteFile(filepath.Join(uiDir, "BannerUITests.xcodeproj", "project.pbxproj"), []byte(pbxproj), 0o600); err != nil {
		t.Fatal(err)
	}

	scheme := `<?xml version="1.0" encoding="UTF-8"?>
<Scheme LastUpgradeVersion = "1600" version = "1.7">
   <TestAction buildConfiguration = "Release" selectedDebuggerIdentifier = "Xcode.DebuggerFoundation.Debugger.LLDB" selectedLauncherIdentifier = "Xcode.DebuggerFoundation.Launcher.LLDB" shouldUseLaunchSchemeArgsEnv = "YES">
      <Testables>
         <TestableReference skipped = "NO">
            <BuildableReference BuildableIdentifier = "primary" BlueprintIdentifier = "100000000000000000000004" BuildableName = "BannerUITests.xctest" BlueprintName = "BannerUITests" ReferencedContainer = "container:BannerUITests.xcodeproj">
            </BuildableReference>
         </TestableReference>
      </Testables>
   </TestAction>
</Scheme>
`
	if err := os.WriteFile(filepath.Join(schemeDir, "BannerUITests.xcscheme"), []byte(scheme), 0o600); err != nil {
		t.Fatal(err)
	}

	testCmd := exec.Command("xcodebuild", "test",
		"-project", filepath.Join(uiDir, "BannerUITests.xcodeproj"),
		"-scheme", "BannerUITests",
		"-configuration", "Release",
		"-destination", "id="+udid,
		"-derivedDataPath", filepath.Join(uiDir, "DerivedData"),
		"CODE_SIGNING_ALLOWED=YES",
	)
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("XCUITest failed: %v\n%s", err, out)
	}
}

// build.sh bundles --resources before Xcode signs (passing codesign --verify),
// passes --tags and --goflags to Go, links --link static archives and
// --framework names, sets --plist-key entries, and exposes the bundled files
// through ResourceDir() at runtime in the simulator.
func TestIOSSimulatorBuildResourcesTagsAndLinks(t *testing.T) {
	udid := requireIPadSimulator(t)

	hostDir, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()

	// Build a tiny C static archive for arm64-apple-ios18.0-simulator to verify --link.
	sdkBytes, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		t.Fatalf("show-sdk-path: %v", err)
	}
	simSDK := strings.TrimSpace(string(sdkBytes))
	clangBytes, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--find", "clang").Output()
	if err != nil {
		t.Fatalf("find clang: %v", err)
	}
	clang := strings.TrimSpace(string(clangBytes))

	cFile := filepath.Join(tmp, "bridge.c")
	if err := os.WriteFile(cFile, []byte("int nt3d_test_bridge_answer(void) { return 42; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oFile := filepath.Join(tmp, "bridge.o")
	if out, err := exec.Command(clang, "-target", "arm64-apple-ios18.0-simulator", "-isysroot", simSDK, "-c", cFile, "-o", oFile).CombinedOutput(); err != nil {
		t.Fatalf("compiling bridge.c: %v\n%s", err, out)
	}
	aFile := filepath.Join(tmp, "libbridge.a")
	if out, err := exec.Command("xcrun", "ar", "rcs", aFile, oFile).CombinedOutput(); err != nil {
		t.Fatalf("archiving libbridge.a: %v\n%s", err, out)
	}

	resDir1 := filepath.Join(tmp, "res1", "pack")
	resDir2 := filepath.Join(tmp, "res2")
	for _, d := range []string{resDir1, resDir2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(resDir1, "manifest.txt"), []byte("hello-bundle-resource"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resDir2, "second.txt"), []byte("second-dir"), 0o600); err != nil {
		t.Fatal(err)
	}

	appSrc := filepath.Join(tmp, "resapp")
	if err := os.MkdirAll(appSrc, 0o755); err != nil {
		t.Fatal(err)
	}
	hostModBytes, err := os.ReadFile(filepath.Join(hostDir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	var extraReplaces strings.Builder
	for _, line := range strings.Split(string(hostModBytes), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "replace ") {
			extraReplaces.WriteString(line + "\n")
		}
	}
	goMod := "module example.com/resapp\n\ngo 1.26.8\n\nrequire nimbleterminal.dev/nt3d/host v0.0.0\n\nreplace nimbleterminal.dev/nt3d/host => " + hostDir + "\n" + extraReplaces.String()
	if err := os.WriteFile(filepath.Join(appSrc, "go.mod"), []byte(goMod), 0o600); err != nil {
		t.Fatal(err)
	}
	if hostSum, err := os.ReadFile(filepath.Join(hostDir, "go.sum")); err == nil {
		_ = os.WriteFile(filepath.Join(appSrc, "go.sum"), hostSum, 0o600)
	}

	taggedGo := `//go:build custombridge

package main

/*
int nt3d_test_bridge_answer(void);
*/
import "C"

func bridgeAnswer() int { return int(C.nt3d_test_bridge_answer()) }
`
	if err := os.WriteFile(filepath.Join(appSrc, "tagged.go"), []byte(taggedGo), 0o600); err != nil {
		t.Fatal(err)
	}
	mainGo := `package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	nt3dhost "nimbleterminal.dev/nt3d/host"
)

func main() {
	log.Print("UNIFIED_LOG_SENTINEL_42")
	b1, err := os.ReadFile(filepath.Join(nt3dhost.ResourceDir(), "pack", "manifest.txt"))
	if err != nil || strings.TrimSpace(string(b1)) != "hello-bundle-resource" {
		nt3dhost.ShowFailure(fmt.Sprintf("manifest read failed: %q err=%v", string(b1), err))
		return
	}
	b2, err := os.ReadFile(filepath.Join(nt3dhost.ResourceDir(), "second.txt"))
	if err != nil || strings.TrimSpace(string(b2)) != "second-dir" {
		nt3dhost.ShowFailure(fmt.Sprintf("second read failed: %q err=%v", string(b2), err))
		return
	}
	if got := bridgeAnswer(); got != 42 {
		nt3dhost.ShowFailure(fmt.Sprintf("bridgeAnswer = %d, want 42", got))
		return
	}
	_ = os.WriteFile(filepath.Join(os.TempDir(), "verified.txt"), []byte("ok"), 0o600)
}
`
	if err := os.WriteFile(filepath.Join(appSrc, "main.go"), []byte(mainGo), 0o600); err != nil {
		t.Fatal(err)
	}
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = appSrc
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy: %v\n%s", err, out)
	}

	appOut := filepath.Join(tmp, "out")
	bundleID := "dev.nimbleterminal.nt3d.resapp"
	buildCmd := exec.Command("sh", filepath.Join(hostDir, "ios", "build.sh"),
		"--pkg", appSrc,
		"--name", "NT3DResApp",
		"--bundle-id", bundleID,
		"--out", appOut,
		"--tags", "custombridge",
		"--goflags", "-trimpath",
		"--resources", filepath.Join(tmp, "res1"),
		"--resources", resDir2,
		"--link", aFile,
		"--framework", "AVFoundation",
		"--plist-key", "NSCameraUsageDescription=Camera usage test",
		"iphonesimulator",
	)
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build.sh failed: %v\n%s", err, out)
	}

	appBundle := filepath.Join(appOut, "NT3DResApp.app")
	if out, err := exec.Command("codesign", "--verify", "--deep", "--strict", appBundle).CombinedOutput(); err != nil {
		t.Fatalf("codesign verification failed on bundled resources: %v\n%s", err, out)
	}

	if out, err := exec.Command("xcrun", "simctl", "bootstatus", udid, "-b").CombinedOutput(); err != nil {
		t.Fatalf("bootstatus: %v\n%s", err, out)
	}
	if out, err := exec.Command("xcrun", "simctl", "install", udid, appBundle).CombinedOutput(); err != nil {
		t.Fatalf("simctl install: %v\n%s", err, out)
	}
	defer func() {
		_ = exec.Command("xcrun", "simctl", "uninstall", udid, bundleID).Run()
	}()

	launch := exec.Command("xcrun", "simctl", "launch", "--console-pty", "--terminate-running-process", udid, bundleID)
	launch.Env = append(os.Environ(), "SIMCTL_CHILD_NT3D_IOS_EXIT_ON_STOP=1")
	if out, err := launch.CombinedOutput(); err != nil {
		t.Fatalf("simctl launch failed: %v\n%s", err, out)
	}

	containerBytes, err := exec.Command("xcrun", "simctl", "get_app_container", udid, bundleID, "data").Output()
	if err != nil {
		t.Fatalf("get_app_container: %v", err)
	}
	verifiedPath := filepath.Join(strings.TrimSpace(string(containerBytes)), "tmp", "verified.txt")
	got, err := os.ReadFile(verifiedPath)
	if err != nil || string(got) != "ok" {
		t.Fatalf("verified.txt = %q (err=%v), want ok", string(got), err)
	}

	logShow := exec.Command("xcrun", "simctl", "spawn", udid, "log", "show", "--last", "30s", "--predicate", `subsystem == "`+bundleID+`"`)
	logBytes, err := logShow.CombinedOutput()
	if err != nil || !strings.Contains(string(logBytes), "UNIFIED_LOG_SENTINEL_42") {
		t.Fatalf("simulator unified log missing Go log line (err=%v):\n%s", err, logBytes)
	}
}
