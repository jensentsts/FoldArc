import Foundation
#if os(iOS)
import UIKit
import UniformTypeIdentifiers
#endif

// Only call from an explicit picker result. The scope covers the visit,
// including any coordinated reads the caller needs, and closes on error.
enum FolderAccess {
    enum Failure: Error { case permission, cancelled, unavailable }

    #if os(iOS)
    @available(iOS 14.0, *)
    @MainActor static func picker(delegate: UIDocumentPickerDelegate) -> UIDocumentPickerViewController {
        let picker = UIDocumentPickerViewController(forOpeningContentTypes: [.folder], asCopy: false)
        picker.allowsMultipleSelection = false
        picker.delegate = delegate
        return picker
    }
    #elseif os(macOS)
    static func volumes() -> [URL] {
        FileManager.default.mountedVolumeURLs(includingResourceValuesForKeys: [.volumeLocalizedNameKey],
                                               options: [.skipHiddenVolumes]) ?? []
    }
    #endif

    // Run on the host's background queue. Return false to stop. Never
    // resolve a link, descend into a package, or request cloud file data.
    static func list(_ root: URL, cancelled: () -> Bool,
                     visit: (URL, String, Bool, Int?, Int64?) -> Bool) throws {
        guard root.isFileURL, root.startAccessingSecurityScopedResource() else { throw Failure.permission }
        defer { root.stopAccessingSecurityScopedResource() }
        if cancelled() { throw Failure.cancelled }
        var coordinatorError: NSError?
        var readError: Error?
        NSFileCoordinator().coordinate(readingItemAt: root, options: [.withoutChanges], error: &coordinatorError) { folder in
            let keys: Set<URLResourceKey> = [.isDirectoryKey, .isSymbolicLinkKey, .isPackageKey,
                                              .fileSizeKey, .contentModificationDateKey]
            guard let stream = FileManager.default.enumerator(at: folder, includingPropertiesForKeys: Array(keys),
                options: [.skipsSubdirectoryDescendants, .skipsPackageDescendants],
                errorHandler: { _, error in readError = error; return false }) else {
                readError = Failure.unavailable
                return
            }
            do {
                for case let url as URL in stream {
                    if cancelled() { throw Failure.cancelled }
                    let attrs = try url.resourceValues(forKeys: keys)
                    if attrs.isSymbolicLink == true { continue }
                    let dir = attrs.isDirectory == true && attrs.isPackage != true
                    if !visit(url, url.lastPathComponent, dir, dir ? nil : attrs.fileSize,
                              attrs.contentModificationDate.map { Int64($0.timeIntervalSince1970) }) { break }
                }
            } catch { readError = error }
        }
        if let error = coordinatorError { throw error }
        if let error = readError { throw error }
    }
}
