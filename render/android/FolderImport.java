package dev.gofastr.nativeui;

import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.database.Cursor;
import android.net.Uri;
import android.os.Bundle;
import android.os.CancellationSignal;
import android.provider.DocumentsContract;
import android.provider.DocumentsContract.Document;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashSet;
import java.util.List;
import java.util.Set;

/** Scans one SAF tree on the copy worker before opening any snapshots. */
final class FolderImport {
    static final String OPERATION = "folder-import";
    private static final int MAX_DEPTH = 4;
    private static final int MAX_ENTRIES = 8192;
    private static final String[] COLUMNS = {
        Document.COLUMN_DOCUMENT_ID, Document.COLUMN_DISPLAY_NAME, Document.COLUMN_MIME_TYPE,
        Document.COLUMN_FLAGS, Document.COLUMN_SIZE
    };

    static boolean available(Context context) {
        try {
            return new Intent(Intent.ACTION_OPEN_DOCUMENT_TREE).resolveActivity(context.getPackageManager()) != null;
        } catch (RuntimeException ignored) {
            return false;
        }
    }

    private final ContentResolver resolver;
    private final Uri tree;
    private final MultiImport.Request request;
    private final CancellationSignal signal;
    private final Runnable checkCancelled;
    private final Set<String> visited = new HashSet<>();
    private final List<MultiImport.FileMeta> selected = new ArrayList<>();
    private long declaredTotal;

    FolderImport(ContentResolver resolver, Uri tree, MultiImport.Request request,
            CancellationSignal signal, Runnable checkCancelled) {
        this.resolver = resolver;
        this.tree = tree;
        this.request = request;
        this.signal = signal;
        this.checkCancelled = checkCancelled;
    }

    List<MultiImport.FileMeta> scan() throws IOException {
        if (!ContentResolver.SCHEME_CONTENT.equals(tree.getScheme()) || !DocumentsContract.isTreeUri(tree)) {
            throw new IOException("Expected a document tree");
        }
        String root = DocumentsContract.getTreeDocumentId(tree);
        visit(root);
        walk(root, "", 0);
        if (selected.isEmpty()) throw new IOException("No matching files");
        selected.sort((a, b) -> compareNames(a.name, b.name));
        return selected;
    }

    private void visit(String id) throws IOException {
        // Count the root separately. Filtered rows and directories also consume the scan budget.
        if (visited.size() > MAX_ENTRIES || id == null || id.isEmpty() || id.length() > 4096 || !visited.add(id)) {
            throw new IOException("Invalid, repeated or excessive document IDs");
        }
    }

    private static void checkListing(Cursor rows) throws IOException {
        Bundle extras = rows.getExtras();
        if (extras != null && (extras.getBoolean(DocumentsContract.EXTRA_LOADING)
                || extras.containsKey(DocumentsContract.EXTRA_ERROR))) {
            throw new IOException("Incomplete folder listing");
        }
    }

    private void walk(String parent, String prefix, int depth) throws IOException {
        checkCancelled.run();
        Uri children = DocumentsContract.buildChildDocumentsUriUsingTree(tree, parent);
        try (Cursor rows = resolver.query(children, COLUMNS, null, null, null, signal)) {
            if (rows == null) throw new IOException("Missing folder listing");
            int expectedRows = rows.getCount();
            if (expectedRows < 0) throw new IOException("Invalid folder row count");
            checkListing(rows);
            int idColumn = rows.getColumnIndexOrThrow(Document.COLUMN_DOCUMENT_ID);
            int nameColumn = rows.getColumnIndexOrThrow(Document.COLUMN_DISPLAY_NAME);
            int typeColumn = rows.getColumnIndexOrThrow(Document.COLUMN_MIME_TYPE);
            int flagsColumn = rows.getColumnIndexOrThrow(Document.COLUMN_FLAGS);
            int sizeColumn = rows.getColumnIndex(Document.COLUMN_SIZE);
            Set<String> names = new HashSet<>();
            int visitedRows = 0;
            while (rows.moveToNext()) {
                checkCancelled.run();
                visitedRows++;
                String id = rows.getString(idColumn);
                visit(id);
                String name = rows.getString(nameColumn);
                if (name == null || name.length() > MultiImport.MAX_NAME_BYTES
                        || !MultiImport.validLeafName(name) || name.indexOf(':') >= 0
                        || !StandardCharsets.UTF_8.newEncoder().canEncode(name) || !names.add(name)) {
                    throw new IOException("Invalid or duplicate folder entry");
                }
                String type = rows.getString(typeColumn);
                if (rows.isNull(flagsColumn) || (rows.getInt(flagsColumn)
                        & (Document.FLAG_VIRTUAL_DOCUMENT | Document.FLAG_PARTIAL)) != 0) {
                    throw new IOException("Unavailable folder document");
                }
                String relative = prefix + name;
                if (Document.MIME_TYPE_DIR.equals(type)) {
                    if (request.recursive && depth < MAX_DEPTH) walk(id, relative + "/", depth + 1);
                    continue;
                }
                if (!MultiImport.validMediaType(type) || type.indexOf(';') >= 0) {
                    throw new IOException("Invalid document type");
                }
                if (!allowedExtension(name)) continue;
                if (relative.getBytes(StandardCharsets.UTF_8).length > MultiImport.MAX_NAME_BYTES
                        || selected.size() >= request.maxFiles) {
                    throw new IOException("Folder selection exceeds limits");
                }
                long size = sizeColumn < 0 || rows.isNull(sizeColumn) ? -1 : rows.getLong(sizeColumn);
                if (size < -1 || size > request.maxBytes || size > request.maxTotalBytes - declaredTotal) {
                    throw new IOException("Folder selection exceeds byte limit");
                }
                if (size >= 0) declaredTotal += size;
                Uri document = DocumentsContract.buildDocumentUriUsingTree(tree, id);
                selected.add(new MultiImport.FileMeta(document, relative, type, size));
            }
            checkCancelled.run();
            // A remote cursor can also return false when fetching its next window fails.
            if (visitedRows != expectedRows) throw new IOException("Incomplete folder listing");
            checkListing(rows);
        }
    }

    private boolean allowedExtension(String name) {
        if (request.extensions.isEmpty()) return true;
        int dot = name.lastIndexOf('.');
        if (dot < 0) return false;
        String suffix = name.substring(dot);
        for (String extension : request.extensions) {
            if (sameFoldedExtension(suffix, extension)) return true;
        }
        return false;
    }

    // Fold one code point at a time, as Go's strings.EqualFold does.
    private static boolean sameFoldedExtension(String a, String b) {
        int i = 0, j = 0;
        while (i < a.length() && j < b.length()) {
            int left = a.codePointAt(i), right = b.codePointAt(j);
            if (left != right && fold(left) != fold(right)) return false;
            i += Character.charCount(left);
            j += Character.charCount(right);
        }
        return i == a.length() && j == b.length();
    }

    private static int fold(int codePoint) {
        int index = Arrays.binarySearch(SimpleFoldTable.FROM, codePoint);
        return index < 0 ? codePoint : SimpleFoldTable.TO[index];
    }

    // Go orders UTF-8 names by code point. String.compareTo orders UTF-16 code units.
    private static int compareNames(String a, String b) {
        for (int i = 0; i < a.length() && i < b.length();) {
            int left = a.codePointAt(i), right = b.codePointAt(i);
            if (left != right) return Integer.compare(left, right);
            i += Character.charCount(left);
        }
        return Integer.compare(a.length(), b.length());
    }
}
