#!/bin/sh
# Copyright (c) 2026 Neomantra Corp.
# Generate a minimal iOS/iPadOS Swift shell around any Go main package that
# calls nimbleterminal.dev/nt3d/host.Run and build its .app bundle.
set -eu

usage() {
    cat >&2 <<EOF
usage: $0 [options] [iphonesimulator|iphoneos|device]

options:
  --pkg DIR             Go main package directory (default: .)
  --name NAME           Bundle/executable name (default: NT3D<Pkg>)
  --title TITLE         CFBundleDisplayName / CFBundleName
  --bundle-id ID        CFBundleIdentifier
  --out DIR             Output directory (default: bin/ios/<pkg>/<sdk>)
  --signing FILE        Signing xcconfig file (auto-discovered on device builds)
  --tags LIST           Go build tags (repeatable; comma-joined)
  --goflags FLAGS       Extra flags passed to go build in prepare.sh (repeatable)
  --resources DIR       Directory whose contents are copied into the .app before signing (repeatable)
  --plist-key KEY=VAL   Set or override an Info.plist key (repeatable; true/false become booleans)
  --link FILE           Extra static library (.a) to link into the app (repeatable)
  --framework NAME      Extra Apple framework to link (repeatable)
  --xcconfig FILE       Extra xcconfig included after App.xcconfig and Signing.local.xcconfig (repeatable)
  --clean               Remove previous .app bundle, DerivedData, and generated project before building
EOF
    exit 2
}

sh_quote() {
    printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"
}

tmpl=$(cd "$(dirname "$0")" && pwd)
pkg=.
name=
title=
bundle_id=
out=
signing_file=
sdk=iphonesimulator
go_tags=
go_flags=
res_dirs=
extra_ldflags=
extra_xcconfigs=
clean_build=0
clean_app_on_exit=0

plist_tmp=$(mktemp "${TMPDIR:-/tmp}/nt3d-plist.XXXXXX")
cleanup() {
    rm -f "$plist_tmp"
    if [ "$clean_app_on_exit" = "1" ] && [ -n "$out" ] && [ -n "$name" ]; then
        rm -rf "$out/$name.app"
    fi
}
trap cleanup EXIT

while [ $# -gt 0 ]; do
    case "$1" in
        --pkg)
            [ $# -ge 2 ] || usage
            pkg=$2; shift 2 ;;
        --name)
            [ $# -ge 2 ] || usage
            name=$2; shift 2 ;;
        --title)
            [ $# -ge 2 ] || usage
            title=$2; shift 2 ;;
        --bundle-id)
            [ $# -ge 2 ] || usage
            bundle_id=$2; shift 2 ;;
        --out)
            [ $# -ge 2 ] || usage
            out=$2; shift 2 ;;
        --signing)
            [ $# -ge 2 ] || usage
            signing_file=$2; shift 2 ;;
        --tags)
            [ $# -ge 2 ] || usage
            if [ -n "$go_tags" ]; then
                go_tags="$go_tags,$2"
            else
                go_tags=$2
            fi
            shift 2 ;;
        --goflags)
            [ $# -ge 2 ] || usage
            quoted_flags=$(python3 -c 'import shlex, sys; print(" ".join(shlex.quote(t) for t in shlex.split(sys.argv[1])))' "$2")
            if [ -n "$quoted_flags" ]; then
                if [ -n "$go_flags" ]; then
                    go_flags="$go_flags $quoted_flags"
                else
                    go_flags=$quoted_flags
                fi
            fi
            shift 2 ;;
        --resources)
            [ $# -ge 2 ] || usage
            if [ ! -d "$2" ]; then
                echo "build.sh: resource directory does not exist: $2" >&2
                exit 2
            fi
            res_abs=$(cd "$2" && pwd)
            res_dirs="$res_dirs $(sh_quote "$res_abs")"
            shift 2 ;;
        --plist-key)
            [ $# -ge 2 ] || usage
            case "$2" in
                ?*=*) printf '%s\0' "$2" >> "$plist_tmp" ;;
                *) echo "build.sh: --plist-key expects KEY=VALUE, got: $2" >&2; exit 2 ;;
            esac
            shift 2 ;;
        --link)
            [ $# -ge 2 ] || usage
            if [ ! -f "$2" ]; then
                echo "build.sh: static library does not exist: $2" >&2
                exit 2
            fi
            link_abs=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
            extra_ldflags="$extra_ldflags \"$link_abs\""
            shift 2 ;;
        --framework)
            [ $# -ge 2 ] || usage
            if [ -z "$2" ]; then
                echo "build.sh: --framework requires a framework name" >&2
                exit 2
            fi
            extra_ldflags="$extra_ldflags -framework $2"
            shift 2 ;;
        --xcconfig)
            [ $# -ge 2 ] || usage
            if [ ! -f "$2" ]; then
                echo "build.sh: xcconfig file does not exist: $2" >&2
                exit 2
            fi
            xc_abs=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
            extra_xcconfigs="${extra_xcconfigs}#include \"$xc_abs\"
"
            shift 2 ;;
        --clean)
            clean_build=1; shift ;;
        iphonesimulator|iphoneos|device)
            sdk=$1; shift ;;
        *)
            usage ;;
    esac
done

if [ ! -d "$pkg" ]; then
    echo "build.sh: Go package directory does not exist: $pkg" >&2
    exit 2
fi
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
if [ "$clean_build" = "1" ]; then
    rm -rf "$out/$name.app" "$out/DerivedData" "$out/project"
fi

if [ -n "$signing_file" ]; then
    if [ ! -f "$signing_file" ]; then
        echo "build.sh: signing file does not exist: $signing_file" >&2
        exit 2
    fi
    signing_file=$(cd "$(dirname "$signing_file")" && pwd)/$(basename "$signing_file")
elif [ "$sdk" = "device" ]; then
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
    if [ -z "$signing_file" ]; then
        cat >&2 <<EOF
build.sh: device build requires code signing, and no Signing.local.xcconfig was found.
Create Signing.local.xcconfig (setting DEVELOPMENT_TEAM = <TEAM_ID>) in one of:
  - $pkg_dir/Signing.local.xcconfig
  - $pkg_dir/ios/Signing.local.xcconfig
  - $tmpl/Signing.local.xcconfig
  - $(pwd)/Signing.local.xcconfig
or pass --signing FILE.
EOF
        exit 2
    fi
fi

proj_dir="$out/project"
mkdir -p "$proj_dir/$name.xcodeproj"
cp "$tmpl/HostApp.swift" "$proj_dir/HostApp.swift"
cp "$tmpl/HostBridge.h" "$proj_dir/HostBridge.h"

python3 - "$tmpl/Info.plist.tmpl" "$proj_dir/Info.plist" "$title" "$plist_tmp" <<'PY'
import plistlib, sys
from pathlib import Path

tmpl_text = Path(sys.argv[1]).read_text(encoding="utf-8")
# Replace {{TITLE}} via plistlib after parsing placeholder so arbitrary titles
# and --plist-key values are XML-escaped safely.
plist = plistlib.loads(tmpl_text.encode("utf-8"))
title = sys.argv[3]
for k in ("CFBundleDisplayName", "CFBundleName"):
    if plist.get(k) == "{{TITLE}}":
        plist[k] = title

raw_pairs = Path(sys.argv[4]).read_bytes()
if raw_pairs:
    for entry in raw_pairs.split(b"\0"):
        if not entry:
            continue
        k, v = entry.decode("utf-8").split("=", 1)
        if v == "true":
            plist[k] = True
        elif v == "false":
            plist[k] = False
        else:
            plist[k] = v

with Path(sys.argv[2]).open("wb") as f:
    plistlib.dump(plist, f, sort_keys=False)
PY

rm -f "$proj_dir/Signing.local.xcconfig"
if [ -n "$signing_file" ]; then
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
DEBUG_INFORMATION_FORMAT = dwarf-with-dsym
DEPLOYMENT_POSTPROCESSING = YES
STRIP_INSTALLED_PRODUCT = YES
STRIP_STYLE = non-global
COPY_PHASE_STRIP = NO
SWIFT_OBJC_BRIDGING_HEADER = HostBridge.h
OTHER_LDFLAGS = \$(inherited) -Wl,-oso_prefix,. "\$(DERIVED_FILE_DIR)/libnt3dapp.a" -framework Metal -framework QuartzCore -framework UIKit -framework Foundation$extra_ldflags
LD_RUNPATH_SEARCH_PATHS = \$(inherited) @executable_path/Frameworks
#include? "Signing.local.xcconfig"
$extra_xcconfigs
EOF

tags_arg=
if [ -n "$go_tags" ]; then
    tags_arg="-tags $(sh_quote "$go_tags")"
fi

cat > "$proj_dir/prepare.sh" <<EOF
#!/bin/sh
set -eu
export PATH="\$PATH:/opt/homebrew/bin:/usr/local/go/bin:/usr/local/bin"
cd $(sh_quote "$pkg_dir")
case "\$PLATFORM_NAME" in
    iphonesimulator) triple=arm64-apple-ios\$IPHONEOS_DEPLOYMENT_TARGET-simulator ;;
    iphoneos)        triple=arm64-apple-ios\$IPHONEOS_DEPLOYMENT_TARGET ;;
    *) echo "Unsupported iOS platform: \$PLATFORM_NAME" >&2; exit 2 ;;
esac
CC="\$(xcrun --sdk "\$PLATFORM_NAME" --find clang) -target \$triple -isysroot \$SDKROOT" \\
    GOOS=ios GOARCH=arm64 CGO_ENABLED=1 \\
    go build -mod=readonly -trimpath -buildmode=c-archive $tags_arg $go_flags -o "\$DERIVED_FILE_DIR/libnt3dapp.a" .
EOF
chmod +x "$proj_dir/prepare.sh"

cat > "$proj_dir/copy-resources.sh" <<EOF
#!/bin/sh
set -eu
dest="\$TARGET_BUILD_DIR/\$UNLOCALIZED_RESOURCES_FOLDER_PATH"
manifest="\$SRCROOT/.copied-resources.manifest"
mkdir -p "\$dest"
python3 - "\$dest" "\$manifest"$res_dirs <<'PY'
import os, shutil, sys
from pathlib import Path

dest = Path(sys.argv[1])
manifest = Path(sys.argv[2])
sources = [Path(p) for p in sys.argv[3:]]

prev_files = set()
if manifest.is_file():
    for entry in manifest.read_bytes().split(b"\\0"):
        if entry:
            prev_files.add(entry.decode("utf-8"))

curr_files = set()
for src_root in sources:
    if not src_root.is_dir():
        print(f"copy-resources.sh: resource directory missing: {src_root}", file=sys.stderr)
        sys.exit(2)
    for dirpath, _, filenames in os.walk(src_root):
        rel_dir = Path(dirpath).relative_to(src_root)
        target_dir = dest / rel_dir if str(rel_dir) != "." else dest
        target_dir.mkdir(parents=True, exist_ok=True)
        for fname in filenames:
            rel_path = (rel_dir / fname).as_posix() if str(rel_dir) != "." else fname
            curr_files.add(rel_path)
            src_file = Path(dirpath) / fname
            dst_file = dest / rel_path
            if dst_file.exists() or dst_file.is_symlink():
                dst_file.unlink()
            shutil.copy2(src_file, dst_file)

for stale in sorted(prev_files - curr_files, reverse=True):
    stale_path = dest / stale
    if stale_path.is_file() or stale_path.is_symlink():
        stale_path.unlink()
    parent = stale_path.parent
    while parent != dest and parent.exists():
        try:
            parent.rmdir()
        except OSError:
            break
        parent = parent.parent

manifest.write_bytes(b"\\0".join(p.encode("utf-8") for p in sorted(curr_files)))
PY
EOF
chmod +x "$proj_dir/copy-resources.sh"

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
				00100000000000000000000F /* copy-resources.sh */,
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
				00100000000000000000000E /* Copy Resources */,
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
		00100000000000000000000F = {isa = PBXFileReference; lastKnownFileType = text.script.sh; path = "copy-resources.sh"; sourceTree = "<group>";};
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
		00100000000000000000000E /* Copy Resources */ = {
			isa = PBXShellScriptBuildPhase;
			alwaysOutOfDate = 1;
			buildActionMask = 2147483647;
			files = ();
			name = "Copy Resources";
			outputPaths = ();
			runOnlyForDeploymentPostprocessing = 0;
			shellPath = /bin/sh;
			shellScript = "sh \"\$SRCROOT/copy-resources.sh\"\n";
		};
		001000000000000000000010 = {isa = XCConfigurationList; buildConfigurations = (001000000000000000000012,001000000000000000000013); defaultConfigurationIsVisible = 0; defaultConfigurationName = Release;};
		001000000000000000000011 = {isa = XCConfigurationList; buildConfigurations = (001000000000000000000014,001000000000000000000015); defaultConfigurationIsVisible = 0; defaultConfigurationName = Release;};
		001000000000000000000012 = {isa = XCBuildConfiguration; buildSettings = { SDKROOT = iphoneos; }; name = Debug;};
		001000000000000000000013 = {isa = XCBuildConfiguration; buildSettings = { SDKROOT = iphoneos; }; name = Release;};
		001000000000000000000014 = {isa = XCBuildConfiguration; baseConfigurationReference = 001000000000000000000008; buildSettings = { DEPLOYMENT_POSTPROCESSING = NO; STRIP_INSTALLED_PRODUCT = NO; SWIFT_OPTIMIZATION_LEVEL = "-Onone"; }; name = Debug;};
		001000000000000000000015 = {isa = XCBuildConfiguration; baseConfigurationReference = 001000000000000000000008; buildSettings = { SWIFT_OPTIMIZATION_LEVEL = "-O"; }; name = Release;};
	};
	rootObject = 001000000000000000000001;
}
EOF

if [ "${NT3D_IOS_SKIP_XCODEBUILD:-}" = "1" ]; then
    echo "$out/$name.app"
    exit 0
fi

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

clean_app_on_exit=1
xcodebuild -quiet -project "$proj_dir/$name.xcodeproj" -scheme "$name" \
    -configuration Release -destination "$destination" -derivedDataPath "$out/DerivedData" \
    $extra "CONFIGURATION_BUILD_DIR=$out" "CODE_SIGNING_ALLOWED=$signing" build
clean_app_on_exit=0
echo "$out/$name.app"
