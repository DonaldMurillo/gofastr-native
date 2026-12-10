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
import android.provider.CalendarContract;
import android.provider.MediaStore;
import android.provider.OpenableColumns;
import android.util.Base64;
import android.util.Log;
import android.widget.*;
import org.json.*;
import java.io.*;
import java.text.SimpleDateFormat;
import java.util.*;
import java.util.function.Consumer;

/** One foreground device operation, settled once through the Go-owned task ID. */
public final class Services {
    private final GofastrActivity host;
    private final SecureStorage secureStorage;
    private final DeviceLocation location;
    private final Speech speech;
    private final Browser browser;
    private final StreamFiles.Bridge fileBridge;
    private StreamFiles stream;
    private AlertDialog streamDialog;
    private String streamId;
    private Consumer<JSONObject> result;
    private Consumer<Uri> picked;
    private Consumer<Intent> arActivity;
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
    private boolean fileTask;
    private static final int PICK=401, EXPORT=402, CAMERA=403, SHARE=404, MICROPHONE=405, NOTIFICATION=406, CALENDAR=407;
    private static final int AR_ACTIVITY=408;
    Services(GofastrActivity host,StreamFiles.Bridge fileBridge,Bundle state){this.host=host;this.fileBridge=fileBridge;this.location=new DeviceLocation(host);this.secureStorage=new SecureStorage(host,host.workers);this.speech=new Speech(host);this.browser=new Browser(host,state);TransferProvider.clean(host);}
    boolean supportsFileStreams() { return fileBridge != null; }
    public boolean busy(){return result!=null;}
    private boolean begin(Consumer<JSONObject> callback) {if(result!=null){callback.accept(JSON.object("status","failed"));return false;}result=callback;fileTask=false;return true;}
    private void finish(JSONObject outcome) {
        if(disposed)return;
        if(fileTask){JSONObject file=outcome.optJSONObject("file");outcome=JSON.object("status",outcome.optString("status","failed"));if(file!=null)GofastrActivity.put(outcome,"file",file);}
        Consumer<JSONObject> callback=result;result=null;picked=null;arActivity=null;permissionGranted=null;activityCode=0;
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
        if(!begin(callback))return;
        fileTask=true;
        try {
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
    void launchARActivity(Intent intent,Consumer<Intent> callback) {
        if(result==null || activityCode!=0)throw new IllegalStateException("No AR activity slot");
        arActivity=callback;activityCode=AR_ACTIVITY;
        host.startActivityForResult(intent,AR_ACTIVITY);
    }
    public void capture(Consumer<Uri> callback) {
        if(result==null || picked!=null)throw new IllegalStateException("capturePhoto needs a running file or service task with no other picker open");
        try {
            if(!host.canUseCamera()){finish(JSON.object("status","unsupported"));return;}
            if(host.checkSelfPermission(Manifest.permission.CAMERA)!=PackageManager.PERMISSION_GRANTED && declaresCameraPermission()){
                permissionGranted=()->capture(callback);
                host.requestPermissions(new String[]{Manifest.permission.CAMERA},CAMERA);
                return;
            }
            releaseCapture();
            cameraFile=TransferProvider.create(host,"capture.jpg");Uri uri=TransferProvider.uri(host,cameraFile);
            Intent intent=new Intent(MediaStore.ACTION_IMAGE_CAPTURE).putExtra(MediaStore.EXTRA_OUTPUT,uri).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION|Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
            intent.setClipData(ClipData.newRawUri("Photo",uri));picked=callback;activityCode=CAMERA;host.startActivityForResult(intent,CAMERA);
        }catch(Exception e){failed(e);}
    }
    private boolean declaresCameraPermission() throws PackageManager.NameNotFoundException {
        PackageInfo info=host.getPackageManager().getPackageInfo(host.getPackageName(),PackageManager.GET_PERMISSIONS);
        return info.requestedPermissions!=null && Arrays.asList(info.requestedPermissions).contains(Manifest.permission.CAMERA);
    }
    private static boolean calendarText(String text,int maximum) {
        if(text.getBytes(java.nio.charset.StandardCharsets.UTF_8).length>maximum)return false;
        for(int i=0;i<text.length();) {
            int point=text.codePointAt(i);i+=Character.charCount(point);
            if(Character.isISOControl(point) || point>=0xd800 && point<=0xdfff)return false;
        }
        return true;
    }
    private static final java.util.regex.Pattern CALENDAR_TIME=java.util.regex.Pattern.compile("([0-9]{4})-([0-9]{2})-([0-9]{2})T([0-9]{2}):([0-9]{2}):([0-9]{2})(?:\\.([0-9]{1,9}))?(?:Z|([+-])([0-9]{2}):([0-9]{2}))");
    /** Days since 1970-01-01 in the proleptic Gregorian calendar, as Go's time package counts them. */
    private static long calendarDay(long year,int month,int day) {
        year-=month<=2?1:0; // year >= 0 here, so plain division floors.
        long era=year/400,yoe=year-era*400,doy=(153*(month+(month>2?-3:9))+2)/5+day-1,doe=yoe*365+yoe/4-yoe/100+doy;
        return era*146097+doe-719468;
    }
    /** Parses Go's RFC 3339 time. Returns the instant, the UTC midnight of its wall-clock date, and 1 when the wall clock is midnight. */
    static long[] calendarTime(String value) {
        java.util.regex.Matcher match=CALENDAR_TIME.matcher(value);
        if(!match.matches())throw new IllegalArgumentException("Invalid calendar time");
        int year=Integer.parseInt(match.group(1)),month=Integer.parseInt(match.group(2)),day=Integer.parseInt(match.group(3));
        int hour=Integer.parseInt(match.group(4)),minute=Integer.parseInt(match.group(5)),second=Integer.parseInt(match.group(6));
        int[] lengths={31,year%4==0 && (year%100!=0 || year%400==0)?29:28,31,30,31,30,31,31,30,31,30,31};
        if(year<1 || month<1 || month>12 || day<1 || day>lengths[month-1] || hour>23 || minute>59 || second>59)throw new IllegalArgumentException("Invalid calendar time");
        long nanos=match.group(7)==null?0:Long.parseLong((match.group(7)+"00000000").substring(0,9));
        int offset=0;
        if(match.group(8)!=null) {
            int hours=Integer.parseInt(match.group(9)),minutes=Integer.parseInt(match.group(10));
            if(hours>23 || minutes>59)throw new IllegalArgumentException("Invalid calendar offset");
            offset=(match.group(8).equals("-")?-1:1)*(hours*60+minutes);
        }
        long midnight=calendarDay(year,month,day)*86400000L;
        long instant=midnight+(hour*3600L+minute*60L+second)*1000L+nanos/1000000L-offset*60000L;
        if(instant==-62135596800000L)throw new IllegalArgumentException("Zero calendar time");
        return new long[]{instant,midnight,hour==0 && minute==0 && second==0 && nanos==0?1:0};
    }
    private void calendar(JSONObject request) throws Exception {
        if(!"edit".equals(request.optString("operation"))){finish(outcome("unsupported","Android supports only the calendar editor."));return;}
        if(!request.optString("calendarIdentifier").isEmpty()){finish(outcome("unsupported","Android selects the destination in the calendar editor."));return;}
        JSONObject event=request.getJSONObject("event");
        if(request.has("from") || request.has("to") || request.has("limit") || !event.optString("identifier").isEmpty())throw new IllegalArgumentException("Invalid calendar request");
        String title=event.getString("title"),location=event.optString("location"),notes=event.optString("notes");
        long[] start=calendarTime(event.getString("start")),end=calendarTime(event.getString("end"));
        boolean allDay=event.getBoolean("allDay");
        if(title.trim().isEmpty() || !calendarText(title,200) || !calendarText(location,200) || !calendarText(notes,2000) || end[0]<start[0] ||
           allDay && (start[2]==0 || end[2]==0 || end[1]<=start[1])) {
            throw new IllegalArgumentException("Invalid calendar event");
        }
        // Android stores all-day events at UTC midnight of each calendar date.
        long begin=allDay?start[1]:start[0],until=allDay?end[1]:end[0];
        Intent intent=new Intent(Intent.ACTION_INSERT,CalendarContract.Events.CONTENT_URI)
            .putExtra(CalendarContract.EXTRA_EVENT_BEGIN_TIME,begin).putExtra(CalendarContract.EXTRA_EVENT_END_TIME,until)
            .putExtra(CalendarContract.EXTRA_EVENT_ALL_DAY,allDay).putExtra(CalendarContract.Events.TITLE,title)
            .putExtra(CalendarContract.Events.EVENT_LOCATION,location).putExtra(CalendarContract.Events.DESCRIPTION,notes);
        activityCode=CALENDAR;
        try{host.startActivityForResult(intent,CALENDAR);}
        catch(ActivityNotFoundException e){finish(outcome("unsupported","No calendar app is installed."));}
        catch(SecurityException e){finish(outcome("failed","The calendar editor could not be opened."));}
    }
    public void releaseCapture(){if(cameraFile!=null){host.revokeUriPermission(TransferProvider.uri(host,cameraFile),Intent.FLAG_GRANT_READ_URI_PERMISSION|Intent.FLAG_GRANT_WRITE_URI_PERMISSION);TransferProvider.remove(cameraFile);cameraFile=null;}}
    public void shareText(String text,Consumer<JSONObject> callback){run(JSON.object("share",JSON.object("text",text)),callback);}
    public void run(JSONObject request,Consumer<JSONObject> callback) {
        if(!begin(callback))return;
        try {
            if(request.has("calendar")) calendar(request.getJSONObject("calendar"));
            else if(request.has("clipboard")) {
                ClipboardManager clipboard=(ClipboardManager)host.getSystemService(Context.CLIPBOARD_SERVICE);
                clipboard.setPrimaryClip(ClipData.newPlainText("",request.getJSONObject("clipboard").optString("text")));finish(outcome("completed","Copied to clipboard."));
            }else if(request.has("openURL")) openURL(request.getJSONObject("openURL").optString("url"));
            else if(request.has("browser")) {
                if(foreground) browser.open(request.getJSONObject("browser"), taskCallback(this::finish));
                else finish(outcome("cancelled", "Browsing cancelled."));
            }
            else if(request.has("deviceInfo")) finish(DeviceInfo.snapshot(host,request.getJSONObject("deviceInfo")));
            else if(request.has("share")) share(request.getJSONObject("share"));
            else if(request.has("notification")) notification(request.getJSONObject("notification"));
            else if(request.has("audio")) record(request.getJSONObject("audio"));
            else if(request.has("speech")) speech(request.getJSONObject("speech"));
            else if(request.has("network")) {
                if(!host.networkStatusEnabled()){finish(outcome("unsupported","Network status is disabled."));return;}
                finish(NetworkStatus.perform(host,request.getJSONObject("network")));
            }
            else if(request.has("push")) push(request.getJSONObject("push"));
            else if(request.has("incomingShare")) {
                if(!host.incomingSharesEnabled()){finish(outcome("unsupported","The share inbox is disabled."));return;}
                IncomingShares.perform(host,request.getJSONObject("incomingShare"),this::finish);
            }
            else if(request.has("location")) {
                if(!host.locationEnabled()){finish(outcome("unsupported","Location is disabled."));return;}
                location.perform(request.getJSONObject("location"),this::finish);
            }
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
            else if(request.has("widget")) {
                if(!host.widgetsEnabled()){finish(outcome("unsupported","Widgets are disabled."));return;}
                HomeWidget.perform(host,request.getJSONObject("widget"),this::finish);
            }
            else if(request.has("iap")) finish(outcome("unsupported","In-app purchases require the native iOS renderer."));
            else if(request.has("contacts")) contacts(request.getJSONObject("contacts"));
            else if(request.has("extension")) {
                JSONObject operation=request.getJSONObject("extension");String name=operation.optString("name");
                Extensions.Factory factory=Extensions.get(name);
                if(!(factory instanceof Extensions.ServiceFactory) || !"available".equals(factory.capabilities(host).get(name))){finish(outcome("unsupported","This service is not compiled into this app."));return;}
                ((Extensions.ServiceFactory)factory).perform(host,new JSONObject(operation.optString("payload")),taskCallback(value->{
                    String status=value==null?"failed":value.optString("status","failed");JSONObject settled=JSON.object("status",status);
                    String message=plainMessage(value==null?"":value.optString("message",""));if(!message.isEmpty())GofastrActivity.put(settled,"message",message);
                    JSONObject result=value==null?null:value.optJSONObject("result");
                    if("completed".equals(status)){if(result==null){failed(new IllegalStateException("A completed service extension must return a result"));return;}GofastrActivity.put(settled,"extension",result.toString());}
                    finish(settled);
                }));
            }
            else if(request.has("scan")) {
                Extensions.ServiceFactory scanner=Extensions.service(host,"scanner/v1");
                if(scanner==null){finish(outcome("unsupported","Barcode scanning is not compiled into this app."));return;}
                scanner.perform(host,request.getJSONObject("scan"),taskCallback(this::finish));
            }
            else if(request.has("ar")) {
                Extensions.ServiceFactory ar=Extensions.service(host,"ar/v1");
                if(ar==null){finish(outcome("unsupported","Native AR is not compiled into this app."));return;}
                ar.perform(host,request.getJSONObject("ar"),taskCallback(this::finish));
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
    private void contacts(JSONObject request) {
        String field=Contacts.field(request);
        if(field==null){finish(outcome("unsupported","Android picks one phone number or one email address."));return;}
        Intent intent=Contacts.picker(field);
        if(intent.resolveActivity(host.getPackageManager())==null){finish(outcome("unsupported","No contact picker is available."));return;}
        choose(intent,uri->background(()->JSON.object("status","completed","contacts",Contacts.read(host,uri,field))));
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
        if(Build.VERSION.SDK_INT>=33 && host.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)!=PackageManager.PERMISSION_GRANTED){permissionGranted=()->{try{notification(request);}catch(Exception e){failed(e);}};host.requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS},NOTIFICATION);return;}
        if(!manager.areNotificationsEnabled()){finish(JSON.object("status","denied","permission","denied","identifier",id,"message","Notifications are disabled for this app."));return;}
        SimpleDateFormat format=new SimpleDateFormat("yyyy-MM-dd HH:mm",Locale.ROOT);format.setLenient(false);
        String local=request.getString("date")+" "+request.getString("time");
        Date time=format.parse(local);if(time==null || !format.format(time).equals(local))throw new IllegalArgumentException("This local time does not exist");
        long when=time.getTime();if(when<=System.currentTimeMillis())throw new IllegalArgumentException("Choose a future reminder time");
        ReminderReceiver.schedule(host,request,when);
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
            if(!host.canUseMicrophone() || !android.speech.SpeechRecognizer.isRecognitionAvailable(host)){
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
    boolean back(){if(browser.cancel())return true;if(stream!=null){stream.cancel(host.workers);return true;}if(recordingDialog!=null){stopRecording(false);return true;}return busy();}
    void resume(){foreground=true;Runnable speechStart=speechAfterPermission;speechAfterPermission=null;if(speechStart!=null)speechStart.run();}
    void pause(){foreground=false;if(stream!=null)stream.cancel(host.workers);if(recorder!=null)stopRecording(false);speech.cancel();secureStorage.cancel();location.pause();}
    void stopped(){browser.stopped();}
    void save(Bundle state){browser.save(state);}
    void dispose(){disposed=true;browser.dispose();if(stream!=null)stream.cancel(host.workers);if(streamDialog!=null)streamDialog.dismiss();if(streamId!=null)fileBridge.release(streamId);speechAfterPermission=null;speech.cancel();secureStorage.cancel();location.cancel();releaseRecorder();if(recordingDialog!=null)recordingDialog.dismiss();if(recordingLimit!=null)host.main.removeCallbacks(recordingLimit);releaseCapture();result=null;picked=null;arActivity=null;permissionGranted=null;}
    void activityResult(int code,int status,Intent data) {
        if(browser.activityResult(code))return;
        if(code!=activityCode || result==null)return;
        if(code==CALENDAR){finish(outcome("completed","Calendar editor closed. Android does not confirm the event was saved."));return;}
        if(code==SHARE){finish(outcome(status==Activity.RESULT_OK?"completed":"cancelled","Share sheet closed. Android does not confirm delivery."));return;}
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
        if(code==DeviceLocation.PERMISSION_REQUEST){if(result!=null)location.permissionsResult(grants);return;}
        if((code!=CAMERA && code!=MICROPHONE && code!=NOTIFICATION) || result==null)return;
        Runnable granted=permissionGranted;permissionGranted=null;
        if(grants.length>0 && grants[0]==PackageManager.PERMISSION_GRANTED && granted!=null)granted.run();
        else finish(outcome("denied","Permission was denied."));
    }
}
