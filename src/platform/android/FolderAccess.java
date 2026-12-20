package app.foldarc.locations;

import android.content.ContentResolver;
import android.content.Intent;
import android.database.Cursor;
import android.net.Uri;
import android.os.CancellationSignal;
import android.provider.DocumentsContract;
import android.provider.DocumentsContract.Document;
import java.io.IOException;

// API 21+. Pass the intent to the host's Activity Result launcher.
// Visit on an I/O executor. Keep document URIs in the host, not in the index.
public final class FolderAccess {
    private FolderAccess() {}

    public static Intent picker() {
        return new Intent(Intent.ACTION_OPEN_DOCUMENT_TREE)
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION |
                          Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION);
    }

    public static Uri accept(ContentResolver resolver, Intent result, boolean remember)
            throws IOException {
        if (result == null || result.getData() == null) return null;
        Uri tree = result.getData();
        if (!"content".equals(tree.getScheme()) ||
                (result.getFlags() & Intent.FLAG_GRANT_READ_URI_PERMISSION) == 0)
            throw new IOException("No readable document tree");
        DocumentsContract.getTreeDocumentId(tree);
        if (remember) {
            if ((result.getFlags() & Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION) == 0)
                throw new IOException("Provider only granted temporary access");
            resolver.takePersistableUriPermission(tree, Intent.FLAG_GRANT_READ_URI_PERMISSION);
        }
        return tree;
    }

    public static void forget(ContentResolver resolver, Uri tree) {
        resolver.releasePersistableUriPermission(tree, Intent.FLAG_GRANT_READ_URI_PERMISSION);
    }

    public interface Visitor {
        boolean visit(Uri document, String displayName, boolean directory, Long bytes, Long modifiedSeconds);
    }

    // parent == null starts at the chosen tree. The provider checks ancestry.
    public static void list(ContentResolver resolver, Uri tree, Uri parent,
                            CancellationSignal cancel, Visitor visitor) throws IOException {
        cancel.throwIfCanceled();
        String id = parent == null ? DocumentsContract.getTreeDocumentId(tree)
                                   : DocumentsContract.getDocumentId(parent);
        Uri children = DocumentsContract.buildChildDocumentsUriUsingTree(tree, id);
        String[] fields = {Document.COLUMN_DOCUMENT_ID, Document.COLUMN_DISPLAY_NAME,
                           Document.COLUMN_MIME_TYPE, Document.COLUMN_SIZE, Document.COLUMN_LAST_MODIFIED};
        try (Cursor rows = resolver.query(children, fields, null, null, null, cancel)) {
            if (rows == null) throw new IOException("Document provider unavailable");
            while (rows.moveToNext()) {
                cancel.throwIfCanceled();
                if (rows.isNull(0) || rows.isNull(1)) continue;
                Uri child = DocumentsContract.buildDocumentUriUsingTree(tree, rows.getString(0));
                boolean folder = Document.MIME_TYPE_DIR.equals(rows.getString(2));
                if (!visitor.visit(child, rows.getString(1), folder,
                        folder || rows.isNull(3) ? null : rows.getLong(3),
                        rows.isNull(4) ? null : rows.getLong(4) / 1000L)) return;
            }
            if (rows.getExtras().getBoolean(DocumentsContract.EXTRA_LOADING, false))
                throw new IOException("Document provider still loading");
        }
    }
}
