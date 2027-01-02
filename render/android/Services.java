package dev.gofastr.nativeui;

import android.Manifest;
import android.app.*;
import android.content.*;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.media.MediaRecorder;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.OpenableColumns;
import android.util.Base64;
import android.util.Log;
import android.widget.*;
import org.json.*;
import java.io.*;
import java.util.*;
import java.util.function.Consumer;

/** One foreground device operation, settled once through the Go-owned task ID. */
public final class Services {
    private final GofastrActivity host;
    private final SecureStorage secureStorage;
    private final DeviceLocation location;
    private final BackgroundLocation backgroundLocation;
    private final BluetoothLE bluetoothLE;
    private final NfcReader nfc;
    private final CalendarEvents calendar;
    private final Speech speech;
    private final Browser browser;
    private final OAuthLogin oauth;
    private final Passkeys passkeys;
    private final IAP iap;
    private final Contacts contacts;
    private final ClipboardAccess clipboard;
    final MediaControls mediaControls;
    private final PhotoLibrary photoLibrary;
    private final DocumentBookmarks bookmarks;
    private final StreamFiles.Bridge fileBridge;
    private final MultiImport multiImport;
    private final MediaPicker mediaPicker;
    private final DocumentScan documentScan;
    private final PdfPrint pdfPrint;
    private final StreamShare streamShare;
    private StreamFiles stream;
    private AlertDialog streamDialog;
    private String streamId;
    private Consumer<JSONObject> result;
    private Extensions.ForegroundAction extensionAction;
    private Extensions.ServiceFactory activeExtension;
    private Consumer<Uri> picked;
    private Consumer<Intent> arActivity;
    private java.util.function.BiConsumer<Integer,Intent> extensionResult;
    private Runnable permissionGranted;
    private Runnable speechAfterPermission;
    private int activityCode;
    private File cameraFile,recordingFile;
    private MediaRecorder recorder;
    private AlertDialog recordingDialog;
    private Runnable recordingLimit;
    private long recordingStarted;
    private int maximumDuration,maximumBytes;
    private boolean recordingFinishing,disposed,foreground;
    private AppEventRelay.GeofenceRelay geofenceRelay;
    final WindowBrightness brightness = new WindowBrightness();
    private boolean fileTask;
    private static final int PICK=401, EXPORT=402, CAMERA=403, SHARE=404, MICROPHONE=405, NOTIFICATION=406, CALENDAR=407;
    private static final int AR_ACTIVITY=408, EXTENSION_RESULT=417;
    // Keep late picker results separate from a replacement task and from scan codes (0x800+).
    private static final int FIRST_BATCH = 0x400, LAST_BATCH = 0x7ff;
    private static final String NEXT_BATCH = "gofastr.files.nextBatch";
    private int nextBatch;
    Services(GofastrActivity host,StreamFiles.Bridge fileBridge,Bundle state){this.host=host;this.fileBridge=fileBridge;
        nextBatch = state == null ? FIRST_BATCH : state.getInt(NEXT_BATCH, FIRST_BATCH);
        this.multiImport=new MultiImport(fileBridge,new MultiImport.Host(){
        @Override public void launchPicker(Intent intent){
            activityCode = nextBatch;
            nextBatch = nextBatch == LAST_BATCH ? FIRST_BATCH : nextBatch + 1;
            host.startActivityForResult(intent, activityCode);
        }
        @Override public boolean canCopyFor(Object owner){return host.ownsForegroundFileTask(owner);}
        @Override public Runnable showProgress(String title,Runnable onCancel){ProgressBar progress=new ProgressBar(host);progress.setIndeterminate(true);AlertDialog dialog=new AlertDialog.Builder(host).setTitle(title).setView(progress).setCancelable(true).setNegativeButton("Cancel",(d,which)->onCancel.run()).setOnCancelListener(d->onCancel.run()).show();return dialog::dismiss;}
        @Override public ContentResolver contentResolver(){return host.getContentResolver();}
        @Override public String cacheDirectory(){return host.getCacheDir().getAbsolutePath();}
        @Override public void runOnWorker(Runnable task){host.workers.execute(task);}
        @Override public void runOnMain(Runnable task){host.main.post(task);}
    });this.mediaPicker=new MediaPicker(fileBridge,new MediaPicker.Host(){
        @Override public void launchPicker(Intent intent){
            activityCode = nextBatch;
            nextBatch = nextBatch == LAST_BATCH ? FIRST_BATCH : nextBatch + 1;
            host.startActivityForResult(intent, activityCode);
        }
        @Override public boolean canCopyFor(Object owner){return host.ownsForegroundFileTask(owner);}
        @Override public Runnable showProgress(String title,Runnable onCancel){ProgressBar progress=new ProgressBar(host);progress.setIndeterminate(true);AlertDialog dialog=new AlertDialog.Builder(host).setTitle(title).setView(progress).setCancelable(true).setNegativeButton("Cancel",(d,which)->onCancel.run()).setOnCancelListener(d->onCancel.run()).show();return dialog::dismiss;}
        @Override public ContentResolver contentResolver(){return host.getContentResolver();}
        @Override public String cacheDirectory(){return host.getCacheDir().getAbsolutePath();}
        @Override public void runOnWorker(Runnable task){host.workers.execute(task);}
        @Override public void runOnMain(Runnable task){host.main.post(task);}
        @Override public boolean photoPickerAvailable(){return MediaPicker.photoPickerAvailable(host);}
        @Override public MediaPicker.VideoMetadata probeVideoMetadata(Uri uri){return MediaPicker.extractVideoMetadata(host, uri);}
    });this.documentScan=new DocumentScan(host,fileBridge,state);this.pdfPrint=new PdfPrint(host);this.streamShare=new StreamShare(fileBridge,new StreamShare.Host(){
        @Override public Context context(){return host;}
        @Override public boolean ownsForegroundTask(Object owner){return host.ownsForegroundFileTask(owner);}
        @Override public Runnable showProgress(String title,Runnable onCancel){ProgressBar progress=new ProgressBar(host);progress.setIndeterminate(true);AlertDialog dialog=new AlertDialog.Builder(host).setTitle(title).setView(progress).setCancelable(true).setNegativeButton("Cancel",(d,which)->onCancel.run()).setOnCancelListener(d->onCancel.run()).show();return dialog::dismiss;}
        @Override public void launchChooser(Intent chooserIntent){host.startActivityForResult(chooserIntent,StreamShare.REQUEST_CODE);}
        @Override public void runOnWorker(Runnable task){host.workers.execute(task);}
        @Override public void runOnMain(Runnable task){host.main.post(task);}
        @Override public Runnable postDelayedOnMain(Runnable task,long delayMillis){host.main.postDelayed(task,delayMillis);return ()->host.main.removeCallbacks(task);}
    });this.location=new DeviceLocation(host);this.backgroundLocation=new BackgroundLocation(host);this.bluetoothLE=new BluetoothLE(host,()->foreground);this.nfc=new NfcReader(host,()->foreground);this.calendar=new CalendarEvents(host);this.secureStorage=new SecureStorage(host,host.workers);this.speech=new Speech(host);this.browser=new Browser(host,state);this.oauth=new OAuthLogin(browser,host.oauthRedirectURI());this.passkeys=new Passkeys(host,host.main::post,host.passkeyRPIDs());this.iap=host.createIAP(()->foreground);this.contacts=new Contacts(host,host.workers,host.contactsProviderEnabled());this.clipboard=new ClipboardAccess(host,host.workers,host.main::post);this.photoLibrary=new PhotoLibrary(host,host.workers);this.bookmarks=new DocumentBookmarks(host,fileBridge,host.workers);this.mediaControls=new MediaControls(host,host::backgroundAudioEnabled);TransferProvider.clean(host);PdfPrint.cleanTempFiles(host.getCacheDir());}
    void setGeofenceRelay(AppEventRelay.GeofenceRelay relay) { this.geofenceRelay = relay; }
    boolean supportsFileStreams() { return fileBridge != null; }
    boolean supportsStreamShare() { return StreamShare.available(host, fileBridge); }
    List<String> sharingOperations() { return StreamShare.operations(host, fileBridge); }
    void cancelStreamShare() { streamShare.cancel(); }
    void cancelUnstartedStreamShare(String id) { if (fileBridge != null && id != null && !id.isEmpty()) fileBridge.closeShare(id); }
    boolean supportsMultiImport() { return fileBridge != null && MultiImport.available(host); }
    boolean supportsFolderImport() { return fileBridge != null && FolderImport.available(host); }
    boolean supportsMediaPick() { return fileBridge != null && MediaPicker.available(host); }
    boolean supportsDocumentScan() { return documentScan.available(); }
    void cancelDocumentScan() { documentScan.cancel(); }
    void cancelContacts() { contacts.cancel(); }
    boolean supportsDocumentBookmarks() { return fileBridge != null && DocumentBookmarks.available(host); }
    void fileSettled(String id) { multiImport.settled(id); mediaPicker.settled(id); }
    void cancelPrint() { pdfPrint.cancel(); }
    boolean supportsOAuth() { return oauth.available(host); }
    boolean supportsPasskeys() { return passkeys.available(); }
    boolean isOAuthCallback(Intent intent) { return oauth.reserved(intent); }
    void cancelOAuth() { oauth.cancel(); }
    void cancelPasskeys() { passkeys.cancel(); }
    List<String> iapOperations() { return iap == null ? Collections.emptyList() : iap.operations(); }
    List<String> clipboardOperations() { return clipboard.operations(); }
    public boolean busy(){return result!=null;}
    private boolean begin(Consumer<JSONObject> callback) {if(result!=null){callback.accept(JSON.object("status","failed"));return false;}result=callback;fileTask=false;return true;}
    private void finish(JSONObject outcome) {
        if(disposed)return;
        if (extensionAction != null) {
            extensionAction.close();
            extensionAction = null;
        }
        if(fileTask){
            JSONObject file=outcome.optJSONObject("file");
            JSONObject bookmark=outcome.optJSONObject("bookmark");
            JSONArray bookmarkList=outcome.optJSONArray("bookmarks");
            String grantStatus=outcome.optString("grantStatus","");
            JSONObject media=outcome.optJSONObject("media");
            outcome=JSON.object("status",outcome.optString("status","failed"));
            if(file!=null)GofastrActivity.put(outcome,"file",file);
            if(bookmark!=null)GofastrActivity.put(outcome,"bookmark",bookmark);
            if(bookmarkList!=null)GofastrActivity.put(outcome,"bookmarks",bookmarkList);
            if(!grantStatus.isEmpty())GofastrActivity.put(outcome,"grantStatus",grantStatus);
            if(media!=null)GofastrActivity.put(outcome,"media",media);
        }
        Consumer<JSONObject> callback=result;result=null;activeExtension=null;picked=null;arActivity=null;permissionGranted=null;activityCode=0;
        stream=null;
        if(streamDialog!=null){streamDialog.dismiss();streamDialog=null;}
        fileTask=false;
        if(callback!=null)callback.accept(outcome);
    }
    /** Binds a library callback to the current task: it settles that task once, on main, and is ignored after the task ends. */
    private Consumer<JSONObject> taskCallback(Consumer<JSONObject> settle){
        Consumer<JSONObject> task=result;boolean[] fired={false};
        return value->{
            Runnable run=()->{if(fired[0] || result!=task || disposed)return;fired[0]=true;settle.accept(value);};
            if(android.os.Looper.myLooper()==android.os.Looper.getMainLooper())run.run();else host.main.post(run);
        };
    }
    /** Keeps a library's message only when Go will accept it: plain text up to 512 bytes. */
    private static String plainMessage(String message){
        if(message==null || message.isEmpty() || message.getBytes(java.nio.charset.StandardCharsets.UTF_8).length>512 || message.matches("(?s).*[\\p{Cntrl}].*"))return "";
        return message;
    }
    public static JSONObject outcome(String status,String message){return JSON.object("status",status,"message",message);}
    private void network(JSONObject request, boolean admittedAction) throws Exception {
        if (!"request-local-access".equals(request.optString("operation"))) {
            if (!host.networkStatusEnabled()) finish(outcome("unsupported", "Network status is disabled."));
            else finish(NetworkStatus.perform(host, request));
            return;
        }
        if (!host.localNetworkEnabled()) {
            finish(outcome("unsupported", "Local network requests are disabled."));
            return;
        }
        if (request.length() != 1 || !admittedAction || !foreground || disposed) {
            finish(outcome("cancelled", "Local network access needs a foreground action."));
            return;
        }
        JSONObject granted = JSON.object("status", "completed", "network", JSON.object("localAccessGranted", true));
        if (Build.VERSION.SDK_INT < 37 || host.getApplicationInfo().targetSdkVersion < 37) {
            finish(granted);
            return;
        }
        String permission = "android.permission.ACCESS_LOCAL_NETWORK";
        Consumer<JSONObject> done = taskCallback(this::finish);
        host.requestExtensionPermissions(new String[]{permission}, grants ->
            done.accept(Boolean.TRUE.equals(grants.get(permission)) ? granted :
                outcome("denied", "Local network access was denied.")));
    }

    private void failed(Exception e){Log.e("gofastr-native","device operation failed",e);releaseCapture();finish(outcome(e instanceof SecurityException?"denied":"failed",e instanceof SecurityException?"Access was denied.":"The device operation failed."));}
    public static byte[] read(InputStream input,int maximum) throws IOException {
        if(input==null)throw new IOException("No file content");
        return Bounded.read(input,maximum,"File exceeds the transfer limit");
    }
    public static JSONObject document(String name,String type,byte[] bytes){
        if(name==null || name.isEmpty() || name.equals(".") || name.equals("..") || name.getBytes(java.nio.charset.StandardCharsets.UTF_8).length>200 || name.contains("/") || name.contains("\\") || name.matches("(?s).*[\\p{Cntrl}].*") || type==null || type.length()>128 || !type.matches("[A-Za-z0-9!#$&^_.+-]+/[A-Za-z0-9!#$&^_.+-]+(?:;[^\\r\\n\\x00-\\x1f]*)?") || bytes.length>1<<20)throw new IllegalArgumentException("Invalid private document");
        return JSON.object("name",name,"mediaType",type,"data",Base64.encodeToString(bytes,Base64.NO_WRAP));
    }
    private void background(ThrowingSupplier operation) {
        host.workers.execute(()->{try{JSONObject value=operation.get();host.main.post(()->finish(value));}catch(Exception e){host.main.post(()->failed(e));}});
    }
    interface ThrowingSupplier {JSONObject get() throws Exception;}
    public void files(String id,JSONObject request,Consumer<JSONObject> callback) {
        files(id,request,false,null,callback);
    }
    public void files(String id,JSONObject request,boolean admittedAction,Object owner,Consumer<JSONObject> callback) {
        if(!begin(callback))return;
        fileTask=true;
        try {
            if (DocumentBookmarks.handles(request)) {
                bookmarks.perform(id, request, admittedAction && foreground, owner, taskCallback(this::finish));
                return;
            }
            if (request.has("folderPick")) {
                multiImport.startFolder(id, request.optJSONObject("folderPick"), admittedAction && foreground, owner, taskCallback(this::finish));
                return;
            }
            if (request.has("multiPick")) {
                multiImport.start(id, request.optJSONObject("multiPick"), admittedAction && foreground, owner, taskCallback(this::finish));
                return;
            }
            if (request.has("mediaPick")) {
                mediaPicker.start(id, request.optJSONObject("mediaPick"), admittedAction && foreground, owner, taskCallback(this::finish));
                return;
            }
            JSONObject scan = request.optJSONObject("documentScan");
            if (scan != null) {
                documentScan.start(id, scan.optLong("maxPages", -1), scan.optLong("maxBytes", -1), admittedAction, owner,
                    status -> finish(JSON.object("status", status)));
                return;
            }
            if (request.has("streamPick") || request.has("streamExport")) {
                streamFiles(id, request);
                return;
            }
            JSONObject extension=request.optJSONObject("extension");
            if(extension!=null){Extensions.Factory factory=Extensions.get(extension.optString("name"));if(!(factory instanceof Extensions.FileFactory)){finish(JSON.object("status","unsupported"));return;}((Extensions.FileFactory)factory).acquire(host,new JSONObject(extension.optString("payload")),taskCallback(this::finish));return;}
            JSONObject pick=request.optJSONObject("pick"),export=request.optJSONObject("export");
            if(pick!=null) {
                Intent intent=new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");intent.putExtra(Intent.EXTRA_TITLE,pick.optString("title"));
                choose(intent,uri->background(()->{
                    String name="document",type=host.getContentResolver().getType(uri);
                    try(Cursor cursor=host.getContentResolver().query(uri,new String[]{OpenableColumns.DISPLAY_NAME},null,null,null)){if(cursor!=null && cursor.moveToFirst())name=cursor.getString(0);}
                    if(name==null || name.isEmpty())name="document";
                    JSONArray extensions=JSON.array(pick,"extensions");boolean allowed=extensions.length()==0;for(int i=0;i<extensions.length();i++)if(name.toLowerCase(Locale.ROOT).endsWith(extensions.optString(i).toLowerCase(Locale.ROOT)))allowed=true;if(!allowed)throw new IOException("This file type is not accepted");
                    byte[] bytes=read(host.getContentResolver().openInputStream(uri),Math.min(1<<20,pick.optInt("maxBytes")));
                    return JSON.object("status","completed","file",document(name,type==null?"application/octet-stream":type,bytes));
                }));
            }else if(export!=null) {
                Intent intent=new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType(export.optString("mediaType"));intent.putExtra(Intent.EXTRA_TITLE,export.optString("name"));
                picked=uri->background(()->{byte[] bytes=Base64.decode(export.optString("data"),Base64.DEFAULT);if(bytes.length>1<<20)throw new IOException("Export too large");try(OutputStream output=host.getContentResolver().openOutputStream(uri,"wt")){if(output==null)throw new IOException("No export destination");output.write(bytes);}return JSON.object("status","completed");});activityCode=EXPORT;host.startActivityForResult(intent,EXPORT);
            }else finish(JSON.object("status","unsupported"));
        }catch(Exception e){failed(e);}
    }
    private void streamFiles(String id, JSONObject request) {
        if (fileBridge == null || id.isEmpty()) { finish(outcome("unsupported","")); return; }
        streamId = id;
        JSONObject export = request.optJSONObject("streamExport");
        boolean exporting = export != null;
        String type = exporting ? Intent.normalizeMimeType(export.optString("mediaType")) : "*/*";
        Intent intent = new Intent(exporting ? Intent.ACTION_CREATE_DOCUMENT : Intent.ACTION_OPEN_DOCUMENT)
            .addCategory(Intent.CATEGORY_OPENABLE).setType(type);
        intent.putExtra(Intent.EXTRA_TITLE, exporting ? export.optString("name") : request.optJSONObject("streamPick").optString("title"));
        choose(intent, uri -> {
            if (!ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())) { finish(outcome("failed", "")); return; }
            StreamFiles task = new StreamFiles(fileBridge, id);
            stream = task;
            Consumer<JSONObject> settle = taskCallback(this::finish);
            streamDialog = new AlertDialog.Builder(host)
                .setTitle(exporting ? "Exporting file" : "Importing file")
                .setNegativeButton("Cancel", (dialog, which) -> task.cancel(host.workers))
                .setOnCancelListener(dialog -> task.cancel(host.workers)).show();
            host.workers.execute(() -> {
                String status = task.transfer(host.getContentResolver(), uri, host.getCacheDir().getAbsolutePath(), exporting);
                settle.accept(outcome(status, ""));
            });
        });
    }
    public void choose(Intent intent,Consumer<Uri> callback) {
        if(result==null || picked!=null)throw new IllegalStateException("choose needs a running file or service task with no other picker open");
        picked=callback;activityCode=PICK;
        try{host.startActivityForResult(intent,PICK);}catch(Exception e){failed(e);}
    }
    /** ExtensionHost.launchForResult: one activity per running file or service task; the callback settles it. */
    public void launchForResult(Intent intent,java.util.function.BiConsumer<Integer,Intent> callback) {
        if(result==null || activityCode!=0 || picked!=null || callback==null)throw new IllegalStateException("launchForResult needs a running file or service task with no other activity open");
        extensionResult=callback;activityCode=EXTENSION_RESULT;
        try{host.startActivityForResult(intent,EXTENSION_RESULT);}catch(Exception e){extensionResult=null;activityCode=0;failed(e);}
    }
    void launchARActivity(Intent intent,Consumer<Intent> callback) {
        if(result==null || activityCode!=0)throw new IllegalStateException("No AR activity slot");
        arActivity=callback;activityCode=AR_ACTIVITY;
        host.startActivityForResult(intent,AR_ACTIVITY);
    }
    public void capture(Consumer<Uri> callback) {
        if(result==null || picked!=null)throw new IllegalStateException("capturePhoto needs a running file or service task with no other picker open");
        try {
            if(!host.canUseCamera()){finish(JSON.object("status","unsupported"));return;}
            if(needsCameraPermission(host)){
                permissionGranted=()->capture(callback);
                host.requestPermissions(new String[]{Manifest.permission.CAMERA},CAMERA);
                return;
            }
            releaseCapture();
            cameraFile=TransferProvider.create(host,"capture.jpg");Uri uri=TransferProvider.uri(host,cameraFile);
            picked=callback;activityCode=CAMERA;host.startActivityForResult(DocumentScan.cameraIntent(uri),CAMERA);
        }catch(Exception e){failed(e);}
    }
    static boolean needsCameraPermission(Context host) throws PackageManager.NameNotFoundException {
        if (host.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) return false;
        PackageInfo info=host.getPackageManager().getPackageInfo(host.getPackageName(),PackageManager.GET_PERMISSIONS);
        return info.requestedPermissions!=null && Arrays.asList(info.requestedPermissions).contains(Manifest.permission.CAMERA);
    }
    private void calendar(JSONObject request) throws Exception {
        if ("edit".equals(request.optString("operation"))) {
            if (!request.optString("calendarIdentifier").isEmpty()) {
                finish(outcome("unsupported", "Choose the destination in the calendar editor."));
                return;
            }
            Intent intent = CalendarEvents.editor(request);
            activityCode = CALENDAR;
            try { host.startActivityForResult(intent, CALENDAR); }
            catch (ActivityNotFoundException e) { finish(outcome("unsupported", "No calendar app is installed.")); }
            catch (SecurityException e) { finish(outcome("failed", "The calendar editor could not be opened.")); }
        } else if (host.calendarProviderEnabled()) {
            calendar.perform(request, taskCallback(this::finish));
        } else {
            finish(outcome("unsupported", "Calendar provider access is disabled."));
        }
    }
    public void releaseCapture(){if(cameraFile!=null){host.revokeUriPermission(TransferProvider.uri(host,cameraFile),Intent.FLAG_GRANT_READ_URI_PERMISSION|Intent.FLAG_GRANT_WRITE_URI_PERMISSION);TransferProvider.remove(cameraFile);cameraFile=null;}}
    public void shareText(String text,Consumer<JSONObject> callback){run(JSON.object("share",JSON.object("text",text)),callback);}
    void runBrightness(JSONObject request, long generation, Consumer<JSONObject> callback) {
        if (!begin(callback)) return;
        finish(brightness.perform(request, host.getWindow(), generation));
    }
    void runStreamShare(String serviceId, JSONObject shareRequest, boolean admittedAction, Object owner, Consumer<JSONObject> callback) {
        if (!begin(callback)) {
            cancelUnstartedStreamShare(serviceId);
            return;
        }
        streamShare.start(serviceId, shareRequest, admittedAction && foreground, owner, taskCallback(this::finish));
    }
    public void run(JSONObject request,Consumer<JSONObject> callback) {
        run(request, false, null, null, null, ScreenOrientation.INELIGIBLE, -1, callback);
    }
    void run(JSONObject request,boolean admittedAction,Object owner,KeepAwake.Scope scope,ClipboardAccess.Owner clipboardOwner,long orientationLease,long actionGeneration,Consumer<JSONObject> callback) {
        if (request.has("bluetoothLE") && (!admittedAction || !foreground)) {
            callback.accept(BluetoothLE.cancelled());
            return;
        }
        if(!begin(callback))return;
        try {
            if(request.has("calendar")) calendar(request.getJSONObject("calendar"));
            else if(request.has("clipboard")) clipboard.perform(request.getJSONObject("clipboard"),clipboardOwner,taskCallback(this::finish));
            else if(request.has("openURL")) openURL(request.getJSONObject("openURL").optString("url"));
            else if(request.has("handoff")) finish(SystemHandoff.open(host, request.optJSONObject("handoff"), foreground && !disposed));
            else if(request.has("appSettings")) finish(AppSettings.perform(host, request.getJSONObject("appSettings"), admittedAction && foreground));
            else if(request.has("keepAwake")) finish(host.keepAwake.perform(scope,request.getJSONObject("keepAwake")));
            else if(request.has("browser")) {
                if(foreground) browser.open(request.getJSONObject("browser"), taskCallback(this::finish));
                else finish(outcome("cancelled", "Browsing cancelled."));
            }
            else if(request.has("authentication")) {
                JSONObject authentication=request.optJSONObject("authentication");
                if(authentication==null) finish(outcome("failed", "The sign-in request is invalid."));
                else oauth.open(authentication, admittedAction && foreground, taskCallback(this::finish));
            }
            else if(request.has("passkey")) {
                JSONObject passkey=request.optJSONObject("passkey");
                if(passkey==null) finish(outcome("failed", "The passkey request is invalid."));
                else passkeys.run(passkey, admittedAction && foreground, owner, taskCallback(this::finish));
            }
            else if(request.has("storeReview")) {
                finish(StoreReview.request(host, request.optJSONObject("storeReview"), admittedAction && foreground));
            }
            else if(request.has("statusBar")) {
                String operation = request.getJSONObject("statusBar").optString("operation");
                finish(JSON.object("status", host.statusBarAppearance(operation, admittedAction && foreground)));
            }
            else if(request.has("deviceInfo")) {
                JSONObject snapshot = request.getJSONObject("deviceInfo");
                String operation = snapshot.optString("operation");
                finish("thermal".equals(operation) ? ThermalStatus.snapshot(host, snapshot)
                        : "locale".equals(operation) ? DeviceLocale.read(host, snapshot)
                        : DeviceInfo.snapshot(host, snapshot));
            }
            else if(request.has("orientation")) {
                String status = host.requestOrientation(request.getJSONObject("orientation").optString("operation"), orientationLease);
                finish(outcome(status, "completed".equals(status) ? "App orientation request accepted." : ""));
            }
            else if(request.has("print")) pdfPrint.start(request.optJSONObject("print"), admittedAction, owner, taskCallback(this::finish));
            else if(request.has("share")) {
                JSONObject shareRequest = request.getJSONObject("share");
                if (StreamShare.isStreamShare(shareRequest)) finish(outcome("failed", "Streamed file sharing requires an admitted service ID."));
                else share(shareRequest);
            }
            else if(request.has("notification")) notification(request.getJSONObject("notification"));
            else if(request.has("audio")) record(request.getJSONObject("audio"));
            else if(request.has("audioRoute")) {
                finish(AudioObserver.selectRoute(host, request.optJSONObject("audioRoute"),
                        admittedAction && foreground && !disposed && !host.isFinishing()));
            }
            else if(request.has("mediaControls")) mediaControls.perform(request.optJSONObject("mediaControls"), admittedAction && foreground, taskCallback(this::finish));
            else if(request.has("speech")) speech(request.getJSONObject("speech"));
            else if(request.has("network")) network(request.getJSONObject("network"), admittedAction);
            else if(request.has("push")) push(request.getJSONObject("push"));
            else if(request.has("incomingShare")) {
                if(!host.incomingSharesEnabled()){finish(outcome("unsupported","The share inbox is disabled."));return;}
                IncomingShares.perform(host,request.getJSONObject("incomingShare"),this::finish);
            }
            else if(request.has("location")) {
                if(!host.locationEnabled()){finish(outcome("unsupported","Location is disabled."));return;}
                JSONObject loc = request.getJSONObject("location");
                if(Geofences.isGeofenceOperation(loc)) {
                    finish(Geofences.perform(host, loc, host.geofencesEnabled(), host.backgroundLocationEnabled(), admittedAction && foreground));
                } else if(BackgroundLocation.isBackgroundOperation(loc)) {
                    backgroundLocation.perform(loc, host.backgroundLocationEnabled(), admittedAction && foreground, taskCallback(this::finish));
                } else {
                    location.perform(loc,this::finish);
                }
            }
            else if(request.has("bluetoothLE")) bluetoothLE.perform(request.getJSONObject("bluetoothLE"),owner,taskCallback(this::finish));
            else if(request.has("nfc")) nfc.perform(request.getJSONObject("nfc"),admittedAction,owner,taskCallback(this::finish));
            else if(request.has("secureStorage")) {
                if(!host.secureStorageEnabled()){finish(outcome("unsupported","Secure storage is disabled."));return;}
                JSONObject secure=request.getJSONObject("secureStorage");
                if("biometric".equals(secure.optString("protection")) && !host.biometricsEnabled()){finish(outcome("unsupported","Biometric authentication is disabled."));return;}
                secureStorage.perform(secure,value -> {
                    if(!host.biometricsEnabled() && value.optJSONObject("secureStorage")!=null)GofastrActivity.put(value.optJSONObject("secureStorage"),"biometricAvailable",false);
                    finish(value);
                });
            }
            else if(request.has("refresh")) {
                if(!host.backgroundRefreshEnabled()){finish(outcome("unsupported","Background refresh is disabled."));return;}
                JSONObject operation=request.getJSONObject("refresh");
                background(()->BackgroundJobs.perform(host,operation));
            }
            else if(request.has("backgroundJob")) {
                Map<String, Integer> ids = host.backgroundJobIDs();
                if (ids.isEmpty()) { finish(outcome("unsupported", "Background jobs are disabled.")); return; }
                JSONObject operation = request.getJSONObject("backgroundJob");
                background(() -> NamedBackgroundJobs.perform(host, ids, operation));
            }
            else if(request.has("widget")) {
                if(!host.widgetsEnabled()){finish(outcome("unsupported","Widgets are disabled."));return;}
                HomeWidget.perform(host,request.getJSONObject("widget"),this::finish);
            }
            else if(request.has("quickActions")) {
                if(!QuickActions.available(host)){finish(outcome("unsupported","Quick actions are unavailable."));return;}
                QuickActions.perform(host,request.getJSONObject("quickActions"),this::finish);
            }
            else if(request.has("iap")) {
                JSONObject operation=request.getJSONObject("iap");
                if(!iapOperations().contains(operation.optString("operation"))){finish(outcome("unsupported","This purchase operation is unavailable."));return;}
                iap.perform(operation, host.foregroundAction(owner, actionGeneration), taskCallback(this::finish));
            }
            else if(request.has("contacts")) contacts.start(request.getJSONObject("contacts"),admittedAction && foreground,owner,taskCallback(this::finish));
            else if(request.has("savePhoto")) {
                JSONObject savePhoto = request.optJSONObject("savePhoto");
                if (savePhoto == null) finish(outcome("failed", "The photo save request is invalid."));
                else photoLibrary.save(savePhoto, admittedAction && foreground, taskCallback(this::finish));
            }
            else if(request.has("extension")) {
                JSONObject operation=request.getJSONObject("extension");String name=operation.optString("name");
                Extensions.Factory factory=Extensions.get(name);
                if(!(factory instanceof Extensions.ServiceFactory) || !"available".equals(factory.capabilities(host).get(name))){finish(outcome("unsupported","This service is not compiled into this app."));return;}
                JSONObject payload = new JSONObject(operation.optString("payload"));
                Consumer<JSONObject> completion = taskCallback(value -> {
                    String status=value==null?"failed":value.optString("status","failed");JSONObject settled=JSON.object("status",status);
                    String message=plainMessage(value==null?"":value.optString("message",""));if(!message.isEmpty())GofastrActivity.put(settled,"message",message);
                    JSONObject result=value==null?null:value.optJSONObject("result");
                    if("completed".equals(status)){if(result==null){failed(new IllegalStateException("A completed service extension must return a result"));return;}GofastrActivity.put(settled,"extension",result.toString());}
                    finish(settled);
                });
                boolean admitted = admittedAction && foreground && !disposed;
                activeExtension = (Extensions.ServiceFactory)factory;
                if (factory instanceof Extensions.ScopedServiceFactory) {
                    Extensions.ForegroundScope extensionScope = admitted ? host.foregroundExtensionScope(owner) : null;
                    ((Extensions.ScopedServiceFactory)factory).perform(host, payload, extensionScope, completion);
                } else if (factory instanceof Extensions.ActionServiceFactory) {
                    if (admitted && owner != null && !host.isFinishing()) {
                        extensionAction = new Extensions.ForegroundAction(owner);
                    }
                    ((Extensions.ActionServiceFactory)factory).perform(host, payload, extensionAction, completion);
                } else {
                    activeExtension.perform(host, payload, admitted, owner, completion);
                }
            }
            else if(request.has("scan")) {
                Extensions.ServiceFactory scanner=Extensions.service(host,"scanner/v1");
                if(scanner==null){finish(outcome("unsupported","Barcode scanning is not compiled into this app."));return;}
                boolean admitted = admittedAction && foreground && !disposed;
                scanner.perform(host,request.getJSONObject("scan"),admitted,owner,taskCallback(this::finish));
            }
            else if(request.has("ar")) {
                Extensions.ServiceFactory ar=Extensions.service(host,"ar/v1");
                if(ar==null){finish(outcome("unsupported","Native AR is not compiled into this app."));return;}
                boolean admitted = admittedAction && foreground && !disposed;
                ar.perform(host,request.getJSONObject("ar"),admitted,owner,taskCallback(this::finish));
            }
            else finish(outcome("unsupported","This service is unavailable."));
        }catch(Exception e){failed(e);}
    }
    private void openURL(String value) {
        java.net.URI url = WebLinks.parse(value);
        if (url == null) { finish(outcome("failed","The web URL is invalid.")); return; }
        Intent intent = new Intent(Intent.ACTION_VIEW, Uri.parse(url.toASCIIString()).normalizeScheme())
                .addCategory(Intent.CATEGORY_BROWSABLE);
        try {
            host.startActivity(intent);
            finish(outcome("completed","Link handed off to Android."));
        } catch (ActivityNotFoundException e) {
            finish(outcome("unsupported","No app can open this web URL."));
        } catch (SecurityException e) {
            finish(outcome("denied","Android blocked this web URL."));
        }
    }
    private void share(JSONObject request) {
        host.workers.execute(()->{
            try {
                JSONArray files=JSON.array(request,"files");if(files.length()>4)throw new IOException("Too many shared files");
                ArrayList<Uri> uris=new ArrayList<>();String type="text/plain";int total=0;
                for(int i=0;i<files.length();i++) {
                    JSONObject document=files.getJSONObject(i);byte[] bytes=Base64.decode(document.optString("data"),Base64.DEFAULT);total+=bytes.length;if(total>1<<20)throw new IOException("Share too large");
                    File file=TransferProvider.create(host,document.getString("name"));try(FileOutputStream output=new FileOutputStream(file)){output.write(bytes);}uris.add(TransferProvider.uri(host,file));
                    type=i==0?document.optString("mediaType"):"*/*";
                }
                Intent intent=new Intent(uris.size()>1?Intent.ACTION_SEND_MULTIPLE:Intent.ACTION_SEND).setType(type);
                intent.putExtra(Intent.EXTRA_TEXT,request.optString("text"));intent.putExtra(Intent.EXTRA_SUBJECT,request.optString("title"));
                if(uris.size()==1)intent.putExtra(Intent.EXTRA_STREAM,uris.get(0));else if(uris.size()>1)intent.putParcelableArrayListExtra(Intent.EXTRA_STREAM,uris);
                if(!uris.isEmpty()){ClipData clip=ClipData.newRawUri("Shared file",uris.get(0));for(int i=1;i<uris.size();i++)clip.addItem(new ClipData.Item(uris.get(i)));intent.setClipData(clip);intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);}
                host.main.post(()->{
                    try{activityCode=SHARE;host.startActivityForResult(Intent.createChooser(intent,request.optString("title","Share")),SHARE);}
                    catch(Exception e){failed(e);}
                });
            }catch(Exception e){host.main.post(()->failed(e));}
        });
    }
    private void notification(JSONObject request) throws Exception {
        String operation=request.optString("operation"),id=request.getString("identifier");
        NotificationManager manager=(NotificationManager)host.getSystemService(Context.NOTIFICATION_SERVICE);
        if(operation.equals("cancel")){ReminderReceiver.cancel(host,id);finish(JSON.object("status","completed","identifier",id,"message","Reminder cancelled."));return;}
        if(operation.equals("status")){
            String permission=manager.areNotificationsEnabled()?"authorized":"denied";
            String message=ReminderReceiver.exists(host,id)?"Reminder is scheduled.":"No reminder is scheduled.";
            finish(JSON.object("status","completed","permission",permission,"identifier",id,"message",message));return;
        }
        if(!operation.equals("schedule"))throw new IllegalArgumentException("Unsupported reminder operation");
        ReminderReceiver.PreparedSchedule prepared=ReminderReceiver.prepareSchedule(request,System.currentTimeMillis());
        if(Build.VERSION.SDK_INT>=33 && host.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)!=PackageManager.PERMISSION_GRANTED){permissionGranted=()->{try{notification(request);}catch(Exception e){failed(e);}};host.requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS},NOTIFICATION);return;}
        if(!manager.areNotificationsEnabled()){finish(JSON.object("status","denied","permission","denied","identifier",id,"message","Notifications are disabled for this app."));return;}
        ReminderReceiver.schedule(host,request,prepared);
        finish(JSON.object("status","completed","identifier",id,"permission","authorized","message","Reminder scheduled. Android may delay delivery to save battery."));
    }
    private void push(JSONObject request) {
        if(!Push.available()){finish(outcome("unsupported","Push notifications are not enabled for this build."));return;}
        if("register".equals(request.optString("operation")) && Build.VERSION.SDK_INT>=33 && host.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)!=PackageManager.PERMISSION_GRANTED){
            permissionGranted=()->push(request);
            host.requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS},NOTIFICATION);return;
        }
        NotificationManager manager=(NotificationManager)host.getSystemService(Context.NOTIFICATION_SERVICE);
        Push.perform(host,request,manager.areNotificationsEnabled(),this::finish);
    }
    private void record(JSONObject request) {
        if(!host.canUseMicrophone()){finish(outcome("unsupported","Microphone access is not enabled for this build."));return;}
        if(host.checkSelfPermission(Manifest.permission.RECORD_AUDIO)!=PackageManager.PERMISSION_GRANTED){permissionGranted=()->record(request);host.requestPermissions(new String[]{Manifest.permission.RECORD_AUDIO},MICROPHONE);return;}
        try {
            maximumDuration=request.optInt("maxSeconds");if(maximumDuration==0)maximumDuration=60;
            maximumBytes=request.optInt("maxBytes");if(maximumBytes==0)maximumBytes=1<<20;
            if(maximumDuration<1 || maximumDuration>60 || maximumBytes<1 || maximumBytes>1<<20)throw new IOException("Invalid recording limits");
            recordingFile=File.createTempFile("recording-",".m4a",host.getCacheDir());
            recorder=new MediaRecorder();recorder.setAudioSource(MediaRecorder.AudioSource.MIC);recorder.setOutputFormat(MediaRecorder.OutputFormat.MPEG_4);recorder.setAudioEncoder(MediaRecorder.AudioEncoder.AAC);recorder.setAudioSamplingRate(44100);recorder.setAudioChannels(1);recorder.setAudioEncodingBitRate(64000);recorder.setOutputFile(recordingFile.getAbsolutePath());recorder.setMaxDuration(maximumDuration*1000);recorder.setMaxFileSize(maximumBytes);
            recorder.setOnInfoListener((r,what,extra)->{if(what==MediaRecorder.MEDIA_RECORDER_INFO_MAX_DURATION_REACHED || what==MediaRecorder.MEDIA_RECORDER_INFO_MAX_FILESIZE_REACHED)stopRecording(true);});
            recorder.setOnErrorListener((r,what,extra)->stopRecording(false));recorder.prepare();recorder.start();recordingStarted=android.os.SystemClock.elapsedRealtime();
            recordingDialog=new AlertDialog.Builder(host).setTitle(request.optString("title")).setMessage("Recording. Stop to attach this audio clip.").setNegativeButton("Cancel",(d,w)->stopRecording(false)).setPositiveButton("Stop",(d,w)->stopRecording(true)).create();
            recordingDialog.setOnCancelListener(d->stopRecording(false));recordingDialog.show();
            recordingLimit=()->stopRecording(true);host.main.postDelayed(recordingLimit,maximumDuration*1000L);
        }catch(Exception e){releaseRecorder();failed(e);}
    }
    private void speech(JSONObject request) {
        if("recognize".equals(request.optString("operation"))) {
            if(!host.canUseMicrophone() || !Speech.canRecognize(host, request.optString("policy"))){
                finish(outcome("unsupported","Speech recognition is not available for this build or device."));return;
            }
            if(host.checkSelfPermission(Manifest.permission.RECORD_AUDIO)!=PackageManager.PERMISSION_GRANTED){
                permissionGranted=()->{
                    if(foreground)speech.run(request,this::finish);
                    else speechAfterPermission=()->speech.run(request,this::finish);
                };
                host.requestPermissions(new String[]{Manifest.permission.RECORD_AUDIO},MICROPHONE);return;
            }
        }
        speech.run(request,this::finish);
    }
    private void stopRecording(boolean keep) {
        if(recorder==null || recordingFinishing)return;recordingFinishing=true;
        if(recordingLimit!=null)host.main.removeCallbacks(recordingLimit);
        if(recordingDialog!=null){recordingDialog.dismiss();recordingDialog=null;}
        MediaRecorder active=recorder;recorder=null;File file=recordingFile;recordingFile=null;
        int duration=(int)Math.min(maximumDuration*1000L,android.os.SystemClock.elapsedRealtime()-recordingStarted);
        host.workers.execute(()->{
            JSONObject outcome;
            try{active.stop();active.release();if(keep){byte[] data=read(new FileInputStream(file),maximumBytes);outcome=JSON.object("status","completed","durationMillis",duration,"file",document("Recording.m4a","audio/mp4",data));}else outcome=outcome("cancelled","Recording cancelled.");}
            catch(Exception e){try{active.release();}catch(Exception ignored){}outcome=outcome("failed","The recording could not be saved.");}
            finally{if(file!=null)file.delete();}
            JSONObject settled=outcome;host.main.post(()->{recordingFinishing=false;finish(settled);});
        });
    }
    private void releaseRecorder(){if(recorder!=null){try{recorder.reset();recorder.release();}catch(Exception ignored){}recorder=null;}if(recordingFile!=null){recordingFile.delete();recordingFile=null;}}
    boolean back(){if(browser.cancel() || bluetoothLE.cancel() || nfc.cancel() || bookmarks.cancel() || pdfPrint.cancel() || streamShare.cancel() || documentScan.cancel() || contacts.cancel())return true;if(multiImport.cancelCopy())return true;if(mediaPicker.cancelCopy())return true;if(stream!=null){stream.cancel(host.workers);return true;}if(recordingDialog!=null){stopRecording(false);return true;}return busy();}
    void resume(){foreground=true;if(geofenceRelay!=null)geofenceRelay.foreground(true);bluetoothLE.resume();documentScan.resume();pdfPrint.resume();streamShare.resume();multiImport.resume();mediaPicker.resume();contacts.resume();Runnable speechStart=speechAfterPermission;speechAfterPermission=null;if(speechStart!=null)speechStart.run();}
    void pause(){foreground=false;if(geofenceRelay!=null)geofenceRelay.foreground(false);bluetoothLE.pause();nfc.pause();bookmarks.pause();documentScan.pause();pdfPrint.pause();streamShare.pause();multiImport.pause();mediaPicker.pause();mediaControls.pause();contacts.pause();Extensions.ServiceFactory ext=activeExtension;if(ext!=null)ext.onPause();if(stream!=null)stream.cancel(host.workers);if(recorder!=null)stopRecording(false);speech.cancel();secureStorage.cancel();location.pause();backgroundLocation.pause();}
    void stopped(){brightness.invalidate();bluetoothLE.cancel();nfc.cancel();bluetoothLE.closeSessions();browser.stopped();mediaControls.stopped();contacts.stopped();if(iap!=null)iap.hostStopped();Extensions.ServiceFactory ext=activeExtension;if(ext!=null)ext.onStop();}
    void foregroundScreenLost() {
        Extensions.ForegroundAction action = extensionAction;
        extensionAction = null;
        if (action == null) return;
        try { action.lose(); }
        catch (RuntimeException e) { failed(e); }
    }
    void ownerLost(Object owner) {
        if (extensionAction != null && extensionAction.owner == owner) foregroundScreenLost();
        bluetoothLE.ownerLost(owner);
        nfc.ownerLost(owner);
        passkeys.ownerLost(owner);
        bookmarks.ownerLost(owner);
        documentScan.ownerLost(owner);
        pdfPrint.ownerLost(owner);
        streamShare.ownerLost(owner);
        multiImport.ownerLost(owner);
        mediaPicker.ownerLost(owner);

        contacts.ownerLost(owner);
        if(iap!=null)iap.hostStopped();
        Extensions.ServiceFactory ext=activeExtension;if(ext!=null)ext.ownerLost(owner);
    }
    void save(Bundle state){state.putInt(NEXT_BATCH,nextBatch);browser.save(state);documentScan.save(state);}
    void dispose(){disposed=true;foregroundScreenLost();clipboard.dispose();if(geofenceRelay!=null){geofenceRelay.stop();geofenceRelay=null;}brightness.invalidate();documentScan.dispose();pdfPrint.dispose();streamShare.dispose();bluetoothLE.dispose();bookmarks.dispose();nfc.dispose();calendar.dispose();contacts.dispose();photoLibrary.dispose();oauth.dispose();passkeys.dispose();browser.dispose();mediaControls.dispose();Extensions.ServiceFactory ext=activeExtension;activeExtension=null;if(ext!=null)ext.dispose();if(iap!=null)iap.close();multiImport.dispose();mediaPicker.dispose();if(stream!=null)stream.cancel(host.workers);if(streamDialog!=null)streamDialog.dismiss();if(streamId!=null)fileBridge.release(streamId);speechAfterPermission=null;speech.cancel();secureStorage.cancel();location.cancel();backgroundLocation.dispose();releaseRecorder();if(recordingDialog!=null)recordingDialog.dismiss();if(recordingLimit!=null)host.main.removeCallbacks(recordingLimit);releaseCapture();result=null;picked=null;arActivity=null;extensionResult=null;permissionGranted=null;}
    void activityResult(int code,int status,Intent data) {
        if(documentScan.activityResult(code,status))return;
        if(streamShare.activityResult(code,status))return;
        if(browser.activityResult(code))return;
        if(contacts.activityResult(code,status,data))return;
        if(bookmarks.activityResult(code,status,data))return;
        if (code >= FIRST_BATCH && code <= LAST_BATCH) {
            if (code == activityCode) {
                activityCode = 0;
                if (!mediaPicker.onActivityResult(status, data)) {
                    multiImport.onActivityResult(status, data);
                }
            }
            return;
        }
        if(code!=activityCode || result==null)return;
        if(code==CALENDAR){finish(CalendarEvents.editorClosed());return;}
        if(code==SHARE){finish(outcome(status==Activity.RESULT_OK?"completed":"cancelled","Share sheet closed. Android does not confirm delivery."));return;}
        if(code==EXTENSION_RESULT){
            java.util.function.BiConsumer<Integer,Intent> callback=extensionResult;extensionResult=null;activityCode=0;
            if(callback==null)return;
            try{callback.accept(status,data);}catch(Exception e){failed(e);}
            return;
        }
        if(code==AR_ACTIVITY){
            Consumer<Intent> callback=arActivity;arActivity=null;activityCode=0;
            try{callback.accept(status==Activity.RESULT_OK?data:null);}catch(Exception e){failed(e);}
            return;
        }
        Consumer<Uri> callback=picked;picked=null;activityCode=0;
        if(status!=Activity.RESULT_OK){releaseCapture();finish(JSON.object("status","cancelled"));return;}
        Uri uri=code==CAMERA && cameraFile!=null?Uri.fromFile(cameraFile):data==null?null:data.getData();
        if(uri==null || callback==null){releaseCapture();finish(JSON.object("status","failed"));return;}
        callback.accept(uri);
    }
    void permissionsResult(int code,int[] grants) {
        if(documentScan.permissionsResult(code,grants))return;
        if(contacts.permissionsResult(code,grants))return;
        bluetoothLE.permissionsResult(code,grants);
        if(code==CalendarEvents.PERMISSION_REQUEST){calendar.permissionsResult(grants);return;}
        if(code==DeviceLocation.PERMISSION_REQUEST){if(result!=null)location.permissionsResult(grants);return;}
        if(backgroundLocation.permissionsResult(code,grants))return;
        if((code!=CAMERA && code!=MICROPHONE && code!=NOTIFICATION) || result==null)return;
        Runnable granted=permissionGranted;permissionGranted=null;
        if(grants.length>0 && grants[0]==PackageManager.PERMISSION_GRANTED && granted!=null)granted.run();
        else finish(outcome("denied","Permission was denied."));
    }
}
