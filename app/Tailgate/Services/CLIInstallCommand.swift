import Foundation

/// Builds the shell command shown in Settings for linking the bundled helper
/// into a folder on the user's `PATH`.
enum CLIInstallCommand {
    /// Path of the CLI helper inside the running app bundle.
    static func helperPath(in bundleURL: URL = Bundle.main.bundleURL) -> String {
        bundleURL
            .appendingPathComponent("Contents", isDirectory: true)
            .appendingPathComponent("Helpers", isDirectory: true)
            .appendingPathComponent("tailgate", isDirectory: false)
            .path
    }

    /// `ln -s <helper> .` creates `./tailgate` in the current directory.
    static func make(helperPath: String) -> String {
        "ln -s \(shellQuoted(helperPath)) ."
    }

    /// Single-quote a value for POSIX shells, escaping embedded quotes.
    static func shellQuoted(_ value: String) -> String {
        "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }

    /// True when macOS is running the app from a read-only, randomized App
    /// Translocation path. A symlink into it would go stale on relaunch.
    static func isTranslocated(bundlePath: String = Bundle.main.bundlePath) -> Bool {
        bundlePath.contains("/AppTranslocation/")
    }
}
