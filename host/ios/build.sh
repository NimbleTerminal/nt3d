#!/bin/sh
# Copyright (c) 2026 Neomantra Corp.
# Generate a minimal iOS/iPadOS Swift shell around any Go main package that
# calls nimbleterminal.dev/nt3d/host.Run and build its .app bundle.
set -eu

tmpl=$(cd "$(dirname "$0")" && pwd)
pkg=.
name=
title=
bundle_id=
out=
signing_file=
sdk=iphonesimulator

while [ $# -gt 0 ]; do
    case "$1" in
        --pkg)       pkg=$2; shift 2 ;;
        --name)      name=$2; shift 2 ;;
        --title)     title=$2; shift 2 ;;
        --bundle-id) bundle_id=$2; shift 2 ;;
        --out)       out=$2; shift 2 ;;
        --signing)   signing_file=$2; shift 2 ;;
        iphonesimulator|iphoneos|device) sdk=$1; shift ;;
        *) echo "usage: $0 [--pkg DIR] [--name NAME] [--title TITLE] [--bundle-id ID] [--out DIR] [--signing FILE] [iphonesimulator|iphoneos|device]" >&2; exit 2 ;;
    esac
done

pkg_dir=$(cd "$pkg" && pwd)
base=$(basename "$pkg_dir")
if [ -z "$name" ]; then
    first=$(printf '%s' "$base" | cut -c1 | tr '[:lower:]' '[:upper:]')
    rest=$(printf '%s' "$base" | cut -c2- | tr -cd '[:alnum:]')
    name="NT3D${first}${rest}"
fi
lower=$(printf '%s' "$base" | tr '[:upper:]' '[:lower:]' | tr -cd '[:alnum:]')
[ -n "$title" ] || title="nt3d $base"
[ -n "$bundle_id" ] || bundle_id="dev.nimbleterminal.nt3d.$lower"
[ -n "$out" ] || out="$(pwd)/bin/ios/$lower/$sdk"
mkdir -p "$out"
out=$(cd "$out" && pwd)

if [ -z "$signing_file" ]; then
    for candidate in \
        "$pkg_dir/Signing.local.xcconfig" \
        "$pkg_dir/ios/Signing.local.xcconfig" \
        "$tmpl/Signing.local.xcconfig" \
        "$(pwd)/Signing.local.xcconfig"; do
        if [ -f "$candidate" ]; then
            signing_file=$(cd "$(dirname "$candidate")" && pwd)/$(basename "$candidate")
            break
        fi
    done
fi

proj_dir="$out/project"
mkdir -p "$proj_dir/$name.xcodeproj"
cp "$tmpl/HostApp.swift" "$proj_dir/HostApp.swift"
cp "$tmpl/HostBridge.h" "$proj_dir/HostBridge.h"
sed "s|{{TITLE}}|$title|g" "$tmpl/Info.plist.tmpl" > "$proj_dir/Info.plist"

if [ -n "$signing_file" ] && [ -f "$signing_file" ]; then
    cp "$signing_file" "$proj_dir/Signing.local.xcconfig"
fi

cat > "$proj_dir/App.xcconfig" <<EOF
// Copyright (c) 2026 Neomantra Corp.
SDKROOT = iphoneos
SUPPORTED_PLATFORMS = iphoneos iphonesimulator
IPHONEOS_DEPLOYMENT_TARGET = 18.0
TARGETED_DEVICE_FAMILY = 1,2
ARCHS = arm64
ALWAYS_SEARCH_USER_PATHS = NO
SWIFT_VERSION = 5.0
PRODUCT_NAME = $name
PRODUCT_BUNDLE_IDENTIFIER = $bundle_id
MARKETING_VERSION = 0.1
CURRENT_PROJECT_VERSION = 1
INFOPLIST_FILE = Info.plist
CODE_SIGN_STYLE = Automatic
ENABLE_USER_SCRIPT_SANDBOXING = NO
SWIFT_OBJC_BRIDGING_HEADER = HostBridge.h
OTHER_LDFLAGS = \$(inherited) "\$(DERIVED_FILE_DIR)/libnt3dapp.a" -framework Metal -framework QuartzCore -framework UIKit -framework Foundation
LD_RUNPATH_SEARCH_PATHS = \$(inherited) @executable_path/Frameworks
#include? "Signing.local.xcconfig"
EOF

cat > "$proj_dir/prepare.sh" <<EOF
#!/bin/sh
set -eu
export PATH="\$PATH:/opt/homebrew/bin:/usr/local/go/bin:/usr/local/bin"
cd "$pkg_dir"
case "\$PLATFORM_NAME" in
    iphonesimulator) triple=arm64-apple-ios\$IPHONEOS_DEPLOYMENT_TARGET-simulator ;;
    iphoneos)        triple=arm64-apple-ios\$IPHONEOS_DEPLOYMENT_TARGET ;;
    *) echo "Unsupported iOS platform: \$PLATFORM_NAME" >&2; exit 2 ;;
esac
CC="\$(xcrun --sdk "\$PLATFORM_NAME" --find clang) -target \$triple -isysroot \$SDKROOT" \\
    GOOS=ios GOARCH=arm64 CGO_ENABLED=1 \\
    go build -mod=readonly -buildmode=c-archive -o "\$DERIVED_FILE_DIR/libnt3dapp.a" .
EOF
chmod +x "$proj_dir/prepare.sh"

cat > "$proj_dir/$name.xcodeproj/project.pbxproj" <<EOF
// !\$*UTF8*\$!
{
	archiveVersion = 1;
	classes = {};
	objectVersion = 56;
	objects = {
		001000000000000000000001 /* Project */ = {
			isa = PBXProject;
			buildConfigurationList = 001000000000000000000010;
			compatibilityVersion = "Xcode 14.0";
			developmentRegion = en;
			knownRegions = (en, Base);
			mainGroup = 001000000000000000000002;
			productRefGroup = 001000000000000000000003;
			projectDirPath = "";
			projectRoot = "";
			targets = (001000000000000000000004 /* $name */);
		};
		001000000000000000000002 = {
			isa = PBXGroup;
			children = (
				001000000000000000000005 /* HostApp.swift */,
				001000000000000000000006 /* HostBridge.h */,
				001000000000000000000007 /* Info.plist */,
				001000000000000000000008 /* App.xcconfig */,
				001000000000000000000009 /* prepare.sh */,
				001000000000000000000003 /* Products */,
			);
			sourceTree = "<group>";
		};
		001000000000000000000003 /* Products */ = {
			isa = PBXGroup;
			children = (00100000000000000000000A /* $name.app */);
			name = Products;
			sourceTree = "<group>";
		};
		001000000000000000000004 /* $name */ = {
			isa = PBXNativeTarget;
			buildConfigurationList = 001000000000000000000011;
			buildPhases = (
				00100000000000000000000B /* Build Go archive */,
				00100000000000000000000C /* Sources */,
			);
			buildRules = ();
			dependencies = ();
			name = $name;
			productName = $name;
			productReference = 00100000000000000000000A;
			productType = "com.apple.product-type.application";
		};
		001000000000000000000005 = {isa = PBXFileReference; lastKnownFileType = sourcecode.swift; path = HostApp.swift; sourceTree = "<group>";};
		001000000000000000000006 = {isa = PBXFileReference; lastKnownFileType = sourcecode.c.h; path = HostBridge.h; sourceTree = "<group>";};
		001000000000000000000007 = {isa = PBXFileReference; lastKnownFileType = text.plist.xml; path = Info.plist; sourceTree = "<group>";};
		001000000000000000000008 = {isa = PBXFileReference; lastKnownFileType = text.xcconfig; path = App.xcconfig; sourceTree = "<group>";};
		001000000000000000000009 = {isa = PBXFileReference; lastKnownFileType = text.script.sh; path = "prepare.sh"; sourceTree = "<group>";};
		00100000000000000000000A = {isa = PBXFileReference; explicitFileType = wrapper.application; path = "$name.app"; sourceTree = BUILT_PRODUCTS_DIR;};
		00100000000000000000000B /* Build Go archive */ = {
			isa = PBXShellScriptBuildPhase;
			alwaysOutOfDate = 1;
			buildActionMask = 2147483647;
			files = ();
			name = "Build Go archive";
			outputPaths = (
				"\$(DERIVED_FILE_DIR)/libnt3dapp.a",
			);
			runOnlyForDeploymentPostprocessing = 0;
			shellPath = /bin/sh;
			shellScript = "sh \"\$SRCROOT/prepare.sh\"\n";
		};
		00100000000000000000000C = {
			isa = PBXSourcesBuildPhase;
			buildActionMask = 2147483647;
			files = (00100000000000000000000D /* HostApp.swift */);
			runOnlyForDeploymentPostprocessing = 0;
		};
		00100000000000000000000D = {isa = PBXBuildFile; fileRef = 001000000000000000000005;};
		001000000000000000000010 = {isa = XCConfigurationList; buildConfigurations = (001000000000000000000012,001000000000000000000013); defaultConfigurationIsVisible = 0; defaultConfigurationName = Release;};
		001000000000000000000011 = {isa = XCConfigurationList; buildConfigurations = (001000000000000000000014,001000000000000000000015); defaultConfigurationIsVisible = 0; defaultConfigurationName = Release;};
		001000000000000000000012 = {isa = XCBuildConfiguration; buildSettings = { SDKROOT = iphoneos; }; name = Debug;};
		001000000000000000000013 = {isa = XCBuildConfiguration; buildSettings = { SDKROOT = iphoneos; }; name = Release;};
		001000000000000000000014 = {isa = XCBuildConfiguration; baseConfigurationReference = 001000000000000000000008; buildSettings = { SWIFT_OPTIMIZATION_LEVEL = "-Onone"; }; name = Debug;};
		001000000000000000000015 = {isa = XCBuildConfiguration; baseConfigurationReference = 001000000000000000000008; buildSettings = { SWIFT_OPTIMIZATION_LEVEL = "-O"; }; name = Release;};
	};
	rootObject = 001000000000000000000001;
}
EOF

extra=
case "$sdk" in
    iphonesimulator) destination='generic/platform=iOS Simulator'; signing=YES ;;
    iphoneos)        destination='generic/platform=iOS'; signing=NO ;;
    device)
        udid=${IOS_DEVICE_UDID:-$(python3 -c '
import json, subprocess, tempfile
with tempfile.NamedTemporaryFile(suffix=".json") as f:
    subprocess.run(["xcrun", "devicectl", "--timeout", "5", "list", "devices", "--json-output", f.name], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        devs = json.load(f).get("result", {}).get("devices", [])
    except Exception:
        devs = []
for d in devs:
    hw, conn = d.get("hardwareProperties", {}), d.get("connectionProperties", {})
    if hw.get("reality") == "physical" and hw.get("platform") in ("iOS", "iPadOS") and conn.get("pairingState") == "paired":
        print(hw.get("udid") or d.get("identifier", ""))
        break
')}
        if [ -n "$udid" ]; then
            destination="id=$udid"
        else
            destination='generic/platform=iOS'
        fi
        signing=YES
        extra="-allowProvisioningUpdates -allowProvisioningDeviceRegistration"
        ;;
esac

xcodebuild -quiet -project "$proj_dir/$name.xcodeproj" -scheme "$name" \
    -configuration Release -destination "$destination" -derivedDataPath "$out/DerivedData" \
    $extra "CONFIGURATION_BUILD_DIR=$out" "CODE_SIGNING_ALLOWED=$signing" build
echo "$out/$name.app"
