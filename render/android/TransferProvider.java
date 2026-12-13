package dev.gofastr.nativeui;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.content.pm.PackageManager;
import android.content.pm.ProviderInfo;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;
import android.webkit.MimeTypeMap;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.concurrent.ConcurrentHashMap;

/** Grants access only to bounded, private, randomly named transfer directories. */
public final class TransferProvider extends ContentProvider {
    private static final String CLIPBOARD_PREFIX = "cb-";
    private static final String SHARE_PREFIX = "sh-";
    private static final long SHARE_TTL_MS = 15 * 60 * 1000L;
    private static final int MAX_SHARE_DIRS = 8;
    private static final long MAX_SHARE_CACHE_BYTES = 128L << 20;
    private static final Map<String, String> CLIPBOARD_TYPES = new ConcurrentHashMap<>();
    private static final Map<String, String> SHARE_TYPES = new ConcurrentHashMap<>();
    private static final Object SHARE_CACHE_LOCK = new Object();
    private static final Set<String> PINNED_SHARE_DIRS = new HashSet<>();

    private static File root(Context context) { return new File(context.getCacheDir(),"mobile-transfers"); }
    static String authority(Context context) { return context.getPackageName()+".transfers"; }
    static boolean available(Context context) {
        if (context == null || context.getCacheDir() == null) return false;
        String pkg = context.getPackageName();
        if (pkg == null || pkg.isEmpty()) return false;
        try {
            PackageManager pm = context.getPackageManager();
            if (pm == null) return false;
            ProviderInfo info = pm.resolveContentProvider(authority(context), 0);
            return info != null && pkg.equals(info.packageName) && TransferProvider.class.getName().equals(info.name)
                && !info.exported && info.grantUriPermissions;
        } catch (RuntimeException e) {
            return false;
        }
    }
    public static File create(Context context,String name) throws IOException {
        return createInternal(context, name, "", null);
    }
    static File createClipboard(Context context,String name,String mediaType) throws IOException {
        if (ClipboardText.isBlankName(name) || name.indexOf(':') >= 0) throw new IOException("Invalid transfer name");
        return createInternal(context, name, CLIPBOARD_PREFIX, mediaType);
    }
    static File createShareDirectory(Context context, long plannedBytes) throws IOException {
        if (plannedBytes < 0 || plannedBytes > (64L << 20)) throw new IOException("Invalid streamed share budget");
        synchronized (SHARE_CACHE_LOCK) {
            clean(context);
            sweepShareCache(context, plannedBytes);
            File rootDir = root(context);
            if (!rootDir.exists() && !rootDir.mkdirs() && !rootDir.isDirectory()) {
                throw new IOException("Cannot create transfer root");
            }
            File directory = new File(rootDir, SHARE_PREFIX + UUID.randomUUID().toString());
            if (!directory.mkdirs()) throw new IOException("Cannot create private share transfer");
            File canonicalRoot = rootDir.getCanonicalFile();
            File canonicalDir = directory.getCanonicalFile();
            if (!canonicalDir.getParentFile().equals(canonicalRoot)) {
                directory.delete();
                throw new IOException("Invalid share transfer path");
            }
            PINNED_SHARE_DIRS.add(canonicalDir.getName());
            return directory;
        }
    }
    static void unpinShareDirectory(File shareDir) {
        if (shareDir == null) return;
        synchronized (SHARE_CACHE_LOCK) {
            PINNED_SHARE_DIRS.remove(shareDir.getName());
        }
    }
    static String normalizeMediaType(String mediaType) {
        if (mediaType == null) return null;
        String trimmed = mediaType.trim().toLowerCase(Locale.ROOT);
        int semi = trimmed.indexOf(';');
        if (semi >= 0) trimmed = trimmed.substring(0, semi).trim();
        return trimmed.isEmpty() ? null : trimmed;
    }
    static File createShareFile(Context context, File shareDir, int index, String name, String mediaType) throws IOException {
        if (shareDir == null || index < 0 || index >= 4) throw new IOException("Invalid share file slot");
        if (!validShareFileName(name)) throw new IOException("Invalid transfer name");
        File canonicalRoot = root(context).getCanonicalFile();
        File canonicalShare = shareDir.getCanonicalFile();
        if (!canonicalRoot.equals(canonicalShare.getParentFile()) || !canonicalShare.getName().matches("sh-[a-f0-9-]{36}")) {
            throw new IOException("Invalid share directory");
        }
        File slotDir = new File(canonicalShare, Integer.toString(index));
        if (!slotDir.exists() && !slotDir.mkdirs() && !slotDir.isDirectory()) {
            throw new IOException("Cannot create share slot directory");
        }
        File canonicalSlot = slotDir.getCanonicalFile();
        File file = new File(canonicalSlot, name);
        File canonicalFile = file.getCanonicalFile();
        if (!canonicalShare.equals(canonicalSlot.getParentFile()) || !canonicalSlot.equals(canonicalFile.getParentFile())) {
            throw new IOException("Invalid transfer path");
        }
        String normalizedType = normalizeMediaType(mediaType);
        if (normalizedType != null) {
            SHARE_TYPES.put(canonicalShare.getName() + "/" + index + "/" + name, normalizedType);
        }
        return file;
    }
    static Uri shareUri(Context context, File shareDir, int index, String name) {
        return new Uri.Builder()
            .scheme("content")
            .authority(authority(context))
            .appendPath(shareDir.getName())
            .appendPath(Integer.toString(index))
            .appendPath(name)
            .build();
    }
    static void removeShareDirectory(File shareDir) {
        if (shareDir == null) return;
        synchronized (SHARE_CACHE_LOCK) {
            PINNED_SHARE_DIRS.remove(shareDir.getName());
            String prefix = shareDir.getName() + "/";
            for (String key : new ArrayList<>(SHARE_TYPES.keySet())) {
                if (key.startsWith(prefix)) SHARE_TYPES.remove(key);
            }
            deleteRecursive(shareDir);
        }
    }
    static boolean validShareFileName(String name) {
        if (name == null || name.isEmpty() || name.getBytes(StandardCharsets.UTF_8).length > 200
                || name.contains("/") || name.contains("\\") || name.indexOf(':') >= 0
                || name.equals(".") || name.equals("..")
                || ClipboardText.isBlankName(name) || hasControlOrSurrogate(name)) {
            return false;
        }
        return true;
    }
    private static void sweepShareCache(Context context, long plannedBytes) {
        synchronized (SHARE_CACHE_LOCK) {
            File[] directories = root(context).listFiles();
            if (directories == null) return;
            List<File> shareDirs = new ArrayList<>();
            long totalBytes = 0;
            for (File directory : directories) {
                if (directory.getName().startsWith(SHARE_PREFIX)) {
                    shareDirs.add(directory);
                    totalBytes += directorySize(directory);
                }
            }
            if (shareDirs.size() < MAX_SHARE_DIRS && totalBytes + plannedBytes <= MAX_SHARE_CACHE_BYTES) {
                return;
            }
            shareDirs.sort(Comparator.comparingLong(File::lastModified));
            int remaining = shareDirs.size();
            for (File directory : shareDirs) {
                if (remaining < MAX_SHARE_DIRS && totalBytes + plannedBytes <= MAX_SHARE_CACHE_BYTES) {
                    break;
                }
                if (PINNED_SHARE_DIRS.contains(directory.getName())) {
                    continue;
                }
                long size = directorySize(directory);
                removeShareDirectory(directory);
                remaining--;
                totalBytes = Math.max(0L, totalBytes - size);
            }
        }
    }
    private static long directorySize(File node) {
        if (node == null || !node.exists()) return 0L;
        if (node.isFile()) return node.length();
        File[] children = node.listFiles();
        if (children == null) return 0L;
        long total = 0L;
        for (File child : children) total += directorySize(child);
        return total;
    }
    private static void deleteRecursive(File node) {
        if (node == null || !node.exists()) return;
        if (node.isDirectory()) {
            File[] children = node.listFiles();
            if (children != null) {
                for (File child : children) deleteRecursive(child);
            }
        }
        node.delete();
    }
    private static File createInternal(Context context,String name,String prefix,String mediaType) throws IOException {
        if(name==null || name.isEmpty() || name.getBytes(StandardCharsets.UTF_8).length>200 || name.contains("/") || name.contains("\\") || name.equals(".") || name.equals("..") || hasControlOrSurrogate(name))throw new IOException("Invalid transfer name");
        clean(context);File[] existing=root(context).listFiles();long total=0;int count=0;
        if(existing!=null)for(File directory:existing){if(directory.getName().startsWith(SHARE_PREFIX))continue;File[] files=directory.listFiles();if(files!=null)for(File file:files){count++;total+=file.length();}}
        if(count>=64 || total>=32L<<20)throw new IOException("Private transfer storage is full");
        File directory=new File(root(context),prefix+UUID.randomUUID().toString());
        if(!directory.mkdirs())throw new IOException("Cannot create private transfer");
        File file=new File(directory,name);
        File canonicalRoot=root(context).getCanonicalFile();
        File canonicalDir=directory.getCanonicalFile();
        File canonicalFile=file.getCanonicalFile();
        if(!canonicalDir.getParentFile().equals(canonicalRoot) || !canonicalFile.getParentFile().equals(canonicalDir)) {
            directory.delete();
            throw new IOException("Invalid transfer path");
        }
        if(mediaType!=null && !mediaType.isEmpty())CLIPBOARD_TYPES.put(directory.getName(),mediaType);
        return file;
    }
    private static boolean hasControlOrSurrogate(String value) {
        for (int i = 0; i < value.length(); ) {
            char c = value.charAt(i);
            if (Character.isHighSurrogate(c)) {
                if (i + 1 >= value.length() || !Character.isLowSurrogate(value.charAt(i + 1))) return true;
                int cp = Character.toCodePoint(c, value.charAt(i + 1));
                if (Character.isISOControl(cp)) return true;
                i += 2;
            } else if (Character.isLowSurrogate(c)) {
                return true;
            } else {
                if (Character.isISOControl(c)) return true;
                i++;
            }
        }
        return false;
    }
    public static Uri uri(Context context,File file) {
        return new Uri.Builder().scheme("content").authority(authority(context)).appendPath(file.getParentFile().getName()).appendPath(file.getName()).build();
    }
    static void clean(Context context) {
        synchronized (SHARE_CACHE_LOCK) {
            File[] directories=root(context).listFiles();if(directories==null)return;
            long now=System.currentTimeMillis();
            long before=now-24*60*60*1000L;
            long shareBefore=now-SHARE_TTL_MS;
            for(File directory:directories){
                if(directory.getName().startsWith(SHARE_PREFIX)){
                    if(!PINNED_SHARE_DIRS.contains(directory.getName()) && directory.lastModified()<shareBefore){
                        removeShareDirectory(directory);
                    }
                    continue;
                }
                if(directory.lastModified()<before){File[] files=directory.listFiles();if(files!=null)for(File f:files)f.delete();CLIPBOARD_TYPES.remove(directory.getName());directory.delete();}
            }
        }
    }
    static void remove(File file) {
        if(file!=null){
            File parent=file.getParentFile();
            file.delete();
            if(parent!=null){CLIPBOARD_TYPES.remove(parent.getName());parent.delete();}
        }
    }
    private File resolve(Uri uri) throws FileNotFoundException {
        if(uri==null || getContext()==null)throw new FileNotFoundException();
        List<String> parts=uri.getPathSegments();
        if(parts==null)throw new FileNotFoundException();
        if(parts.size()==2 && parts.get(0).matches("(?:cb-)?[a-f0-9-]{36}")){
            try {
                File directory=new File(root(getContext()),parts.get(0)).getCanonicalFile();
                File file=new File(directory,parts.get(1)).getCanonicalFile();
                if(!file.getParentFile().equals(directory) || !directory.getParentFile().equals(root(getContext()).getCanonicalFile()))throw new FileNotFoundException();
                return file;
            }catch(IOException e){throw new FileNotFoundException();}
        }
        if(parts.size()==3 && parts.get(0).matches("sh-[a-f0-9-]{36}") && parts.get(1).matches("[0-3]") && validShareFileName(parts.get(2))){
            try {
                File canonicalRoot=root(getContext()).getCanonicalFile();
                File shareDir=new File(canonicalRoot,parts.get(0)).getCanonicalFile();
                File slotDir=new File(shareDir,parts.get(1)).getCanonicalFile();
                File file=new File(slotDir,parts.get(2)).getCanonicalFile();
                if(!shareDir.getParentFile().equals(canonicalRoot) || !slotDir.getParentFile().equals(shareDir) || !file.getParentFile().equals(slotDir) || !file.isFile())throw new FileNotFoundException();
                return file;
            }catch(IOException e){throw new FileNotFoundException();}
        }
        throw new FileNotFoundException();
    }
    @Override public boolean onCreate(){return true;}
    @Override public String getType(Uri uri){
        if(uri==null)return "application/octet-stream";
        List<String> parts=uri.getPathSegments();
        if(parts!=null && parts.size()==2){String recorded=CLIPBOARD_TYPES.get(parts.get(0));if(recorded!=null)return recorded;}
        if(parts!=null && !parts.isEmpty() && parts.get(0).startsWith(SHARE_PREFIX)){
            try {
                resolve(uri);
            } catch (FileNotFoundException e) {
                return null;
            }
            String recorded=SHARE_TYPES.get(parts.get(0)+"/"+parts.get(1)+"/"+parts.get(2));
            if(recorded!=null)return recorded;
        }
        String extension=MimeTypeMap.getFileExtensionFromUrl(uri.toString());
        if((extension==null || extension.isEmpty()) && parts!=null && !parts.isEmpty()){
            String name=parts.get(parts.size()-1);int dot=name.lastIndexOf('.');
            if(dot>0 && dot<name.length()-1)extension=name.substring(dot+1);
        }
        String lower=extension==null?"":extension.toLowerCase(Locale.ROOT);
        String type=MimeTypeMap.getSingleton().getMimeTypeFromExtension(lower);
        if(type==null && "png".equals(lower))return "image/png";
        return type==null?"application/octet-stream":type;
    }
    @Override public String[] getStreamTypes(Uri uri,String mimeTypeFilter){
        String type=getType(uri);
        if(type==null)return null;
        if(mimeTypeFilter==null || mimeTypeFilter.equals("*/*") || mimeTypeFilter.equals(type))return new String[]{type};
        int slash=mimeTypeFilter.indexOf('/');
        if(slash>0 && mimeTypeFilter.endsWith("/*") && type.startsWith(mimeTypeFilter.substring(0,slash+1)))return new String[]{type};
        return null;
    }
    @Override public Cursor query(Uri uri,String[] projection,String selection,String[] args,String order) {
        try{File file=resolve(uri);String[] columns=projection==null?new String[]{OpenableColumns.DISPLAY_NAME,OpenableColumns.SIZE}:projection;MatrixCursor cursor=new MatrixCursor(columns);Object[] values=new Object[columns.length];for(int i=0;i<columns.length;i++){if(columns[i].equals(OpenableColumns.DISPLAY_NAME))values[i]=file.getName();if(columns[i].equals(OpenableColumns.SIZE))values[i]=file.length();}cursor.addRow(values);return cursor;}catch(Exception e){return null;}
    }
    @Override public ParcelFileDescriptor openFile(Uri uri,String mode) throws FileNotFoundException {
        if(mode==null || (!mode.equals("r") && !mode.equals("w") && !mode.equals("rw")))throw new FileNotFoundException();
        File file=resolve(uri);
        if(!mode.equals("r") && "clipboard.png".equals(file.getName()))throw new FileNotFoundException();
        if(!mode.equals("r") && file.getParentFile().getName().startsWith(CLIPBOARD_PREFIX))throw new FileNotFoundException();
        if(!mode.equals("r") && file.getParentFile().getParentFile()!=null && file.getParentFile().getParentFile().getName().startsWith(SHARE_PREFIX))throw new FileNotFoundException();
        int flags=mode.equals("r")?ParcelFileDescriptor.MODE_READ_ONLY:ParcelFileDescriptor.MODE_CREATE|ParcelFileDescriptor.MODE_READ_WRITE|ParcelFileDescriptor.MODE_TRUNCATE;
        return ParcelFileDescriptor.open(file,flags);
    }
    @Override public Uri insert(Uri uri,ContentValues values){throw new UnsupportedOperationException();}
    @Override public int update(Uri uri,ContentValues values,String where,String[] args){throw new UnsupportedOperationException();}
    @Override public int delete(Uri uri,String where,String[] args){throw new UnsupportedOperationException();}
}
