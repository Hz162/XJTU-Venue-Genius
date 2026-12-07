import Cocoa
import Carbon
import FlutterMacOS

var savedInputSource: TISInputSource?

func switchImeToEnglish() -> Bool {
    guard let sources = TISCreateInputSourceList(nil, false)?
        .takeRetainedValue() as? [TISInputSource] else {
        return false
    }
    for source in sources {
        let ptr = TISGetInputSourceProperty(source, kTISPropertyInputSourceID)
        if ptr != nil {
            let sourceId = Unmanaged<CFString>
                .fromOpaque(ptr!).takeUnretainedValue() as String
            if sourceId.contains("com.apple.keylayout.US") {
                return TISSelectInputSource(source) == noErr
            }
        }
    }
    return false
}

class MainFlutterWindow: NSWindow {
    override func awakeFromNib() {
        let killTask = Process()
        killTask.launchPath = "/usr/bin/pkill"
        killTask.arguments = ["-x", "xjtu-venue-genius"]
        if (try? killTask.run()) != nil {
            killTask.waitUntilExit()
        }

        let flutterViewController = FlutterViewController()
        let windowFrame = self.frame
        self.contentViewController = flutterViewController
        self.setFrame(windowFrame, display: true)

        self.titlebarAppearsTransparent = true
        self.titleVisibility = .hidden
        self.styleMask.insert(.fullSizeContentView)
        self.isMovableByWindowBackground = true

        RegisterGeneratedPlugins(registry: flutterViewController)

        let imeChannel = FlutterMethodChannel(
            name: "com.xjtu.venue/native",
            binaryMessenger: flutterViewController.engine.binaryMessenger)
        imeChannel.setMethodCallHandler { [weak self] (call, result) in
            if call.method == "saveCurrentIme" {
                savedInputSource = TISCopyCurrentKeyboardInputSource()?.takeRetainedValue()
                result(true)
            } else if call.method == "switchToEnglish" {
                let ok = switchImeToEnglish()
                result(ok)
            } else if call.method == "restoreIme" {
                if let source = savedInputSource {
                    TISSelectInputSource(source)
                    savedInputSource = nil
                }
                result(true)
            } else if call.method == "windowMinimize" {
                self?.miniaturize(nil)
                result(true)
            } else if call.method == "windowMaximize" {
                self?.zoom(nil)
                result(true)
            } else if call.method == "windowClose" {
                self?.close()
                result(true)
            } else if call.method == "windowDrag" {
                if let event = NSApp.currentEvent {
                    self?.performDrag(with: event)
                }
                result(true)
            } else if call.method == "windowBringToFront" {
                self?.deminiaturize(nil)
                NSApp.activate(ignoringOtherApps: true)
                self?.level = .floating
                self?.makeKeyAndOrderFront(nil)
                self?.orderFrontRegardless()
                NSApp.requestUserAttention(.criticalRequest)
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.25) { [weak self] in
                    self?.level = .normal
                }
                result(true)
            } else if call.method == "playAlertSound" {
                if let snd = NSSound(named: NSSound.Name("Glass")) ?? NSSound(named: NSSound.Name("Ping")) {
                    if let copy = snd.copy() as? NSSound {
                        copy.play()
                    } else {
                        snd.play()
                    }
                } else {
                    NSSound.beep()
                }
                result(true)
            } else if call.method == "openExternalUrl" {
                if let args = call.arguments as? [String: Any],
                   let urlStr = args["url"] as? String,
                   let url = URL(string: urlStr) {
                    NSWorkspace.shared.open(url)
                }
                result(true)
            } else {
                result(FlutterMethodNotImplemented)
            }
        }

        NotificationCenter.default.addObserver(
            forName: NSWindow.didResignKeyNotification,
            object: self,
            queue: nil) { _ in
                if let source = savedInputSource {
                    TISSelectInputSource(source)
                }
            }

        NotificationCenter.default.addObserver(
            forName: NSWindow.didBecomeKeyNotification,
            object: self,
            queue: nil) { _ in
                if savedInputSource != nil {
                    _ = switchImeToEnglish()
                }
            }

        super.awakeFromNib()
    }
}
