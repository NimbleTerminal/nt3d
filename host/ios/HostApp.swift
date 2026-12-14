// Copyright (c) 2026 Neomantra Corp.

import UIKit
import QuartzCore
import os

private let processStartTime = CACurrentMediaTime()
private let hostLogger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "dev.nimbleterminal.nt3d.host", category: "host")

private func monotonicSeconds(_ timestamp: CFTimeInterval) -> Double {
    max(0, timestamp - processStartTime)
}

final class HostMetalView: UIView {
    override class var layerClass: AnyClass { CAMetalLayer.self }

    var metalLayer: CAMetalLayer { layer as! CAMetalLayer }

    override var canBecomeFirstResponder: Bool { true }

    override init(frame: CGRect) {
        super.init(frame: frame)
        isOpaque = true
        isMultipleTouchEnabled = true

        let scroll = UIPanGestureRecognizer(target: self, action: #selector(handleScroll(_:)))
        scroll.allowedScrollTypesMask = .all
        scroll.maximumNumberOfTouches = 0
        scroll.cancelsTouchesInView = false
        scroll.delaysTouchesBegan = false
        scroll.delaysTouchesEnded = false
        addGestureRecognizer(scroll)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) is unused")
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if let screen = window?.windowScene?.screen {
            contentScaleFactor = screen.nativeScale
        }
        _ = becomeFirstResponder()
    }

    private func sendTouches(_ touches: Set<UITouch>, phase: Int32, event: UIEvent?) {
        var primary: Int32 = 1
        if let mask = event?.buttonMask, mask.rawValue != 0 {
            primary = mask.contains(.primary) ? 1 : 0
        }
        for touch in touches {
            let id = UInt64(UInt(bitPattern: Unmanaged.passUnretained(touch).toOpaque()))
            let kind: Int32
            switch touch.type {
            case .pencil:
                kind = 1
            case .indirectPointer, .indirect:
                kind = 2
            default:
                kind = 0
            }
            let loc = touch.location(in: self)
            NT3DHostTouch(id, kind, phase, primary, Double(loc.x), Double(loc.y), monotonicSeconds(touch.timestamp))
        }
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
        sendTouches(touches, phase: 0, event: event)
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
        sendTouches(touches, phase: 1, event: event)
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
        sendTouches(touches, phase: 2, event: event)
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {
        sendTouches(touches, phase: 3, event: event)
    }

    @objc private func handleScroll(_ recognizer: UIPanGestureRecognizer) {
        guard recognizer.state == .began || recognizer.state == .changed else { return }
        let delta = recognizer.translation(in: self)
        recognizer.setTranslation(.zero, in: self)
        guard delta.y != 0 else { return }
        let loc = recognizer.location(in: self)
        NT3DHostWheel(Double(loc.x), Double(loc.y), Double(-delta.y), monotonicSeconds(CACurrentMediaTime()))
    }

    private func sendPresses(_ presses: Set<UIPress>, down: Int32) {
        for press in presses {
            guard let key = press.key else { continue }
            var mods: UInt32 = 0
            let flags = key.modifierFlags
            if flags.contains(.shift) { mods |= 1 << 0 }
            if flags.contains(.control) { mods |= 1 << 1 }
            if flags.contains(.alternate) { mods |= 1 << 2 }
            if flags.contains(.command) { mods |= 1 << 3 }
            NT3DHostKey(UInt32(key.keyCode.rawValue), mods, down, 0)
        }
    }

    override func pressesBegan(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        sendPresses(presses, down: 1)
        super.pressesBegan(presses, with: event)
    }

    override func pressesEnded(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        sendPresses(presses, down: 0)
        super.pressesEnded(presses, with: event)
    }

    override func pressesCancelled(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        sendPresses(presses, down: 0)
        super.pressesCancelled(presses, with: event)
    }
}

final class HostViewController: UIViewController {
    private let metalView = HostMetalView(frame: .zero)
    private let failureView = UITextView()
    private var failureHeightConstraint: NSLayoutConstraint?
    private var displayLink: CADisplayLink?
    private var attached = false
    private var recordedFirstFrame = false
    private var shownFailureSeq: UInt64 = 0

    override var preferredScreenEdgesDeferringSystemGestures: UIRectEdge { .all }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black

        metalView.frame = view.bounds
        metalView.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(metalView)

        failureView.isEditable = false
        failureView.isSelectable = true
        failureView.isScrollEnabled = true
        failureView.isHidden = true
        failureView.isAccessibilityElement = true
        failureView.accessibilityIdentifier = "nt3dhost-failure"
        failureView.backgroundColor = UIColor(red: 0.478, green: 0.071, blue: 0.071, alpha: 0.96)
        failureView.textColor = .white
        failureView.font = .monospacedSystemFont(ofSize: 14, weight: .regular)
        failureView.textContainerInset = UIEdgeInsets(top: 12, left: 12, bottom: 12, right: 12)
        failureView.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(failureView)
        let heightConstraint = failureView.heightAnchor.constraint(equalToConstant: 0)
        failureHeightConstraint = heightConstraint
        NSLayoutConstraint.activate([
            failureView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            failureView.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            failureView.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            heightConstraint,
        ])

        NotificationCenter.default.addObserver(
            self, selector: #selector(sceneWillDeactivate(_:)),
            name: UIScene.willDeactivateNotification, object: nil
        )
        NotificationCenter.default.addObserver(
            self, selector: #selector(sceneDidActivate(_:)),
            name: UIScene.didActivateNotification, object: nil
        )
        NotificationCenter.default.addObserver(
            self, selector: #selector(sceneDidEnterBackground(_:)),
            name: UIScene.didEnterBackgroundNotification, object: nil
        )
        NotificationCenter.default.addObserver(
            self, selector: #selector(sceneWillEnterForeground(_:)),
            name: UIScene.willEnterForegroundNotification, object: nil
        )
    }

    private func effectiveInsets() -> UIEdgeInsets {
        var top = max(0, view.safeAreaInsets.top)
        var right = max(0, view.safeAreaInsets.right)
        var bottom = max(0, view.safeAreaInsets.bottom)
        var left = max(0, view.safeAreaInsets.left)

        let bounds = view.bounds
        guard bounds.width > 0, bounds.height > 0 else {
            return UIEdgeInsets(top: top, left: left, bottom: bottom, right: right)
        }

        if let window = view.window,
           let sb = window.windowScene?.statusBarManager,
           !sb.isStatusBarHidden,
           sb.statusBarFrame.height > 0 {
            let space: UICoordinateSpace = window.windowScene?.coordinateSpace ?? window
            let inView = view.convert(sb.statusBarFrame, from: space)
            let overlap = inView.maxY - bounds.minY
            if overlap > top && overlap <= bounds.height * 0.25 {
                top = overlap
            }
        }

        #if compiler(>=6.2)
        if #available(iOS 26.0, *) {
            let vSafe = view.edgeInsets(for: .safeArea(cornerAdaptation: .vertical))
            top = max(top, vSafe.top)
            right = max(right, vSafe.right)
            bottom = max(bottom, vSafe.bottom)
            left = max(left, vSafe.left)

            let topR = ceil(view.effectiveRadius(corner: [.topLeft, .topRight]))
            let botR = ceil(view.effectiveRadius(corner: [.bottomLeft, .bottomRight]))
            if topR > top && (left < topR || right < topR) {
                top = topR
            }
            if botR > bottom && (left < botR || right < botR) {
                bottom = botR
            }
        }
        #endif

        #if compiler(>=6.4.1)
        if #available(iOS 27.1, *) {
            for region in view.reservedRegions(kind: .occlusion) where region.isActive {
                let r = region.frame.intersection(bounds)
                if r.isNull || r.isEmpty {
                    continue
                }
                let dTop = r.maxY - bounds.minY
                let dBottom = bounds.maxY - r.minY
                let dLeft = r.maxX - bounds.minX
                let dRight = bounds.maxX - r.minX
                let best = min(min(dTop, dBottom), min(dLeft, dRight))
                if dTop <= 64 && r.height <= r.width * 1.5 && dTop < bounds.height * 0.5 {
                    top = max(top, dTop)
                } else if best == dTop && dTop < bounds.height * 0.5 {
                    top = max(top, dTop)
                } else if best == dBottom && dBottom < bounds.height * 0.5 {
                    bottom = max(bottom, dBottom)
                } else if best == dLeft && dLeft < bounds.width * 0.5 {
                    left = max(left, dLeft)
                } else if best == dRight && dRight < bounds.width * 0.5 {
                    right = max(right, dRight)
                }
            }
        }
        #endif

        return UIEdgeInsets(top: ceil(top), left: ceil(left), bottom: ceil(bottom), right: ceil(right))
    }

    private func updateFailureBannerLayout() {
        guard !failureView.isHidden else { return }
        let safe = effectiveInsets()
        let inset = UIEdgeInsets(
            top: 12,
            left: max(12, safe.left),
            bottom: max(12, safe.bottom),
            right: max(12, safe.right)
        )
        if failureView.textContainerInset != inset {
            failureView.textContainerInset = inset
        }
        let viewW = view.bounds.width
        let viewH = view.bounds.height
        guard viewW > 0, viewH > 0 else { return }
        let needed = failureView.sizeThatFits(CGSize(width: viewW, height: .greatestFiniteMagnitude)).height
        let target = min(ceil(needed), floor(viewH * 0.5))
        if let c = failureHeightConstraint, abs(c.constant - target) > 0.5 {
            c.constant = target
        }
    }

    private func pollFailure() {
        let seq = NT3DHostFailureSeq()
        guard seq != shownFailureSeq else { return }
        shownFailureSeq = seq
        if let ptr = NT3DHostCopyFailure() {
            let text = String(cString: ptr)
            free(ptr)
            failureView.text = text
            failureView.accessibilityLabel = text
            failureView.accessibilityValue = text
            failureView.isHidden = false
            updateFailureBannerLayout()
            view.setNeedsLayout()
            view.layoutIfNeeded()
        } else {
            failureView.text = nil
            failureView.accessibilityLabel = nil
            failureView.accessibilityValue = nil
            failureView.isHidden = true
            failureHeightConstraint?.constant = 0
            view.setNeedsLayout()
        }
    }

    private func reportMetrics() {
        if let screen = view.window?.windowScene?.screen {
            metalView.contentScaleFactor = screen.nativeScale
        }
        let w = Double(metalView.bounds.width)
        let h = Double(metalView.bounds.height)
        guard w > 0, h > 0 else { return }
        let ratio = Double(metalView.contentScaleFactor > 0 ? metalView.contentScaleFactor : 1)
        let ins = effectiveInsets()
        if !attached {
            attached = true
            let layerPtr = UInt(bitPattern: Unmanaged.passUnretained(metalView.metalLayer).toOpaque())
            NT3DHostAttachLayer(
                layerPtr, w, h, ratio,
                Double(ins.top), Double(ins.right), Double(ins.bottom), Double(ins.left)
            )
            startDisplayLink()
        } else {
            NT3DHostLayout(
                w, h, ratio,
                Double(ins.top), Double(ins.right), Double(ins.bottom), Double(ins.left)
            )
        }
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        updateFailureBannerLayout()
        reportMetrics()
    }

    override func viewSafeAreaInsetsDidChange() {
        super.viewSafeAreaInsetsDidChange()
        updateFailureBannerLayout()
        if attached {
            reportMetrics()
        }
    }

    override func viewLayoutMarginsDidChange() {
        super.viewLayoutMarginsDidChange()
        updateFailureBannerLayout()
        if attached {
            reportMetrics()
        }
    }

    override func viewWillTransition(to size: CGSize, with coordinator: UIViewControllerTransitionCoordinator) {
        super.viewWillTransition(to: size, with: coordinator)
        coordinator.animate(alongsideTransition: { _ in
            self.updateFailureBannerLayout()
            if self.attached {
                self.reportMetrics()
            }
        }, completion: { _ in
            self.updateFailureBannerLayout()
            if self.attached {
                self.reportMetrics()
            }
        })
    }

    private func startDisplayLink() {
        guard displayLink == nil else { return }
        let link = CADisplayLink(target: self, selector: #selector(tick(_:)))
        link.preferredFrameRateRange = CAFrameRateRange(minimum: 60, maximum: 120, preferred: 120)
        link.add(to: .main, forMode: .common)
        displayLink = link
    }

    @objc private func tick(_ link: CADisplayLink) {
        if view.window?.windowScene?.activationState == .background {
            return
        }
        let rc = NT3DHostFrame(monotonicSeconds(link.timestamp))
        if rc == 1 && !recordedFirstFrame {
            recordedFirstFrame = true
            let firstMs = (CACurrentMediaTime() - processStartTime) * 1000.0
            let line = String(format: "firstFrameMs: %.2f\n", firstMs)
            fputs(line, stderr)
            hostLogger.notice("first frame in \(firstMs, format: .fixed(precision: 2)) ms")
            if let logName = ProcessInfo.processInfo.environment["NT3D_IOS_LOG"], !logName.isEmpty {
                let url = URL(fileURLWithPath: NSTemporaryDirectory()).appendingPathComponent("first-frame.txt")
                try? line.write(to: url, atomically: true, encoding: .utf8)
            }
        }
        pollFailure()
    }

    @objc private func sceneWillDeactivate(_ note: Notification) {
        if let scene = view.window?.windowScene, let sender = note.object as? UIScene, sender !== scene {
            return
        }
        NT3DHostActive(0, monotonicSeconds(CACurrentMediaTime()))
        pollFailure()
    }

    @objc private func sceneDidActivate(_ note: Notification) {
        if let scene = view.window?.windowScene, let sender = note.object as? UIScene, sender !== scene {
            return
        }
        NT3DHostActive(1, monotonicSeconds(CACurrentMediaTime()))
        pollFailure()
    }

    @objc private func sceneDidEnterBackground(_ note: Notification) {
        if let scene = view.window?.windowScene, let sender = note.object as? UIScene, sender !== scene {
            return
        }
        displayLink?.isPaused = true
        NT3DHostLifecycle(1, monotonicSeconds(CACurrentMediaTime()))
    }

    @objc private func sceneWillEnterForeground(_ note: Notification) {
        if let scene = view.window?.windowScene, let sender = note.object as? UIScene, sender !== scene {
            return
        }
        NT3DHostLifecycle(0, monotonicSeconds(CACurrentMediaTime()))
        displayLink?.isPaused = false
    }

    deinit {
        NotificationCenter.default.removeObserver(self)
        displayLink?.invalidate()
    }
}

final class HostSceneDelegate: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?

    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options connectionOptions: UIScene.ConnectionOptions) {
        guard let windowScene = scene as? UIWindowScene else { return }
        let win = UIWindow(windowScene: windowScene)
        win.rootViewController = HostViewController()
        win.makeKeyAndVisible()
        window = win
    }
}

@main
final class HostAppDelegate: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        if ProcessInfo.processInfo.environment["NT3D_IOS_KEEP_AWAKE"] == "1" {
            application.isIdleTimerDisabled = true
        }
        NT3DHostStart(CommandLine.argc, CommandLine.unsafeArgv)
        return true
    }

    func application(_ application: UIApplication, configurationForConnecting connectingSceneSession: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let config = UISceneConfiguration(name: "Default Configuration", sessionRole: connectingSceneSession.role)
        config.delegateClass = HostSceneDelegate.self
        return config
    }
}
