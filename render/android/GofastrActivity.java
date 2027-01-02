package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.DatePickerDialog;
import android.app.Dialog;
import android.app.TimePickerDialog;
import android.content.Intent;
import android.content.res.Configuration;
import android.graphics.Color;
import android.graphics.Rect;
import android.graphics.Typeface;
import android.graphics.drawable.ColorDrawable;
import android.hardware.Sensor;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.Editable;
import android.text.InputType;
import android.text.TextWatcher;
import android.util.Log;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.view.WindowInsets;
import android.view.accessibility.AccessibilityNodeInfo;
import android.widget.*;
import org.json.JSONArray;
import org.json.JSONObject;
import java.util.*;
import java.util.concurrent.*;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

/** Native Android controls for the versioned Go screen and behavior protocol. */
public abstract class GofastrActivity extends Activity implements ExtensionHost {
    public interface Backend {
        void start(String directory) throws Exception;
        void stop() throws Exception;
        String root();
        String command(String payload) throws Exception;
        String render(String route,String values) throws Exception;
        default StreamFiles.Bridge streamFiles() { return null; }
    }
    protected abstract Backend createBackend();
    protected String urlScheme() { return ""; }
    protected String oauthRedirectURI() { return ""; }
    protected List<String> passkeyRPIDs() { return Collections.emptyList(); }
    protected List<String> appLinkHosts() { return Collections.emptyList(); }
    protected boolean cameraEnabled() { return false; }
    protected boolean documentScanEnabled() { return false; }
    protected boolean backgroundAudioEnabled() { return false; }
    protected boolean pictureInPictureEnabled() { return false; }
    protected boolean stepsEnabled() { return false; }
    protected boolean microphoneEnabled() { return false; }
    protected boolean incomingSharesEnabled() { return false; }
    protected boolean locationEnabled() { return false; }
    protected boolean geofencesEnabled() { return false; }
    protected boolean backgroundLocationEnabled() { return false; }
    protected boolean bluetoothLEEnabled() { return false; }
    protected boolean nfcEnabled() { return false; }
    protected boolean calendarProviderEnabled() { return false; }
    protected boolean contactsProviderEnabled() { return false; }
    @Override public boolean canUseLocation() { return locationEnabled(); }
    protected boolean secureStorageEnabled() { return false; }
    protected boolean localNetworkEnabled() { return false; }
    protected boolean networkStatusEnabled() { return false; }
    protected boolean biometricsEnabled() { return false; }
    protected boolean widgetsEnabled() { return false; }
    protected boolean backgroundRefreshEnabled() { return false; }
    protected Map<String, Integer> backgroundJobIDs() { return java.util.Collections.emptyMap(); }
    protected IAP createIAP(BooleanSupplier foreground) { return null; }
    private static final ExecutorService lifecycle = Executors.newSingleThreadExecutor();
    final ExecutorService workers = Executors.newFixedThreadPool(4);
    private final ExecutorService snapshots = Executors.newSingleThreadExecutor();
    private final ExecutorService screenReads = Executors.newSingleThreadExecutor();
    private final ExecutorService watches = Executors.newSingleThreadExecutor();
    // Lifecycle and audio visibility must reach Go while a screen handler is blocked.
    private final ExecutorService eventControl = Executors.newSingleThreadExecutor();
    // Network, battery, thermal status and locale each hold an independent long poll.
    private final ExecutorService eventWaits = Executors.newFixedThreadPool(4);
    private final ExecutorService audioWaits = Executors.newFixedThreadPool(2);
    private final ExecutorService motionWaits = Executors.newSingleThreadExecutor();
    private final ExecutorService geofenceWaits = Executors.newSingleThreadExecutor();
    private final ExecutorService backgroundLocationWaits = Executors.newSingleThreadExecutor();
    private final ExecutorService mediaControlsWaits = Executors.newSingleThreadExecutor();
    final Handler main = new Handler(Looper.getMainLooper());
    private final Runnable geofenceMaintenance = this::maintainGeofences;
    private Backend backend;
    private boolean backendAcquired;
    private boolean eventSource, retainingOpen;
    private boolean appVisible;
    private boolean leftSinceAction=true;
    private String lastActionID="";
    private AppEventRelay events;
    private final ArrayDeque<JSONObject> pendingReplies = new ArrayDeque<>();
    private boolean acceptsReplies;
    private MediaControls.EventRelay mediaControlsEvents;
    private BackgroundLocation.EventRelay backgroundLocationEvents;
    private final DeviceLocale deviceLocale = new DeviceLocale(this);
    private String connection = "", activeTab = "", pendingRoute = "";
    private final Map<String,ArrayList<Frame>> stacks = new LinkedHashMap<>();
    private LinearLayout shell, bar, tabs;
    private FrameLayout viewport;
    private Frame current;
    private boolean destroyed, started, foreground, topResumed, navigationPending;
    private final OpenGate opens = new OpenGate();
    private final ArrayDeque<Runnable> pendingReads = new ArrayDeque<>();
    private final Set<String> unmounted = ConcurrentHashMap.newKeySet();
    private int tabChoice;
    private boolean videoPictureInPictureAllowed, inPictureInPictureMode;
    private VideoPlayer pipOwner;
    private Frame pipFrame;
    private final VideoPlayer.PictureInPictureHost videoPipHost = new VideoPlayer.PictureInPictureHost() {
        @Override public boolean isPictureInPictureSupported() {
            return videoPictureInPictureAllowed && !destroyed && !isFinishing()
                    && (current == null || (!current.modal
                            && (current.screen == null || current.screen.optJSONObject("protection") == null)));
        }
        @Override public boolean enterPictureInPicture(VideoPlayer player, int videoWidth, int videoHeight) {
            return enterVideoPictureInPicture(player, videoWidth, videoHeight);
        }
        @Override public void clearPictureInPictureOwner(VideoPlayer player) {
            clearVideoPictureInPictureOwner(player);
        }
    };
    private volatile long clipboardGeneration;
    // viewport/v1: the window's latest size, the one Go last heard, and
    // whether Go accepted the capability.
    private volatile ScreenViewport screenViewport, reportedViewport;
    private volatile boolean viewportEnabled, hasHinge;
    private final Runnable viewportReport = this::sendViewport;
    private long foregroundGeneration;
    private Extensions.ForegroundScope extensionScope;
    private Extensions.PermissionReturn permissionReturn;
    private int watchGeneration;
    private int privacyGeneration;
    private boolean privacyLockPending;
    private String lockedDestination="";
    private AlertDialog presentation;
    private Frame presentationOwner;
    private Services services;
    private StatusBar statusBar;
    private final ScreenOrientation orientation = new ScreenOrientation(this);
    final KeepAwake keepAwake = new KeepAwake();
    final PdfPreview.Coordinator pdfPreviews = new PdfPreview.Coordinator();
    final Appearance appearance = new Appearance(this);
    private JSONObject buildingTheme;
    private final FormControls.Stylist formStylist = new FormControls.Stylist() {
        @Override public int dp(int size) { return GofastrActivity.this.dp(size); }
        @Override public void styleSectionLabel(TextView view) {
            appearance.typography(view, Appearance.Tone.SECTION);
            view.setPadding(dp(4), dp(16), dp(4), dp(8));
        }
        @Override public void styleValueLabel(TextView view) {
            appearance.typography(view, Appearance.Tone.SECONDARY);
            view.setPadding(dp(8), dp(16), dp(4), dp(8));
        }
        @Override public void styleErrorLabel(TextView view) {
            view.setTextSize(13);
            view.setTextColor(effectiveDark() ? 0xffff8a80 : 0xffb3261e);
            view.setPadding(dp(4), dp(4), dp(4), dp(4));
        }
        @Override public void styleInput(EditText view) {
            appearance.apply(view, Appearance.Tone.INPUT);
            view.setTextSize(16);
            view.setPadding(dp(12), dp(14), dp(12), dp(14));
        }
        @Override public void styleToggleButton(Button view) {
            view.setTextSize(14);
            view.setMinWidth(0);
            view.setMinimumWidth(0);
            view.setMinHeight(dp(48));
            view.setPadding(dp(12), dp(8), dp(12), dp(8));
            appearance.apply(view, Appearance.Tone.OUTLINE);
        }
        @Override public void styleSurface(View view) {
            appearance.apply(view, Appearance.Tone.SURFACE);
        }
        @Override public void styleSlider(SeekBar view) {
            appearance.apply(view, Appearance.Tone.ACTION);
        }
        @Override public void styleProgress(ProgressBar view) {
            appearance.apply(view, Appearance.Tone.ACTION);
        }
        @Override public void identify(View view, String id) {
            GofastrActivity.identify(view, id);
        }
    };

    @Override public void onCreate(Bundle state) {
        setTheme(dark()?android.R.style.Theme_Material_NoActionBar:android.R.style.Theme_Material_Light_NoActionBar);
        super.onCreate(state);
        PdfPreview.cleanTempFiles(getCacheDir());
        statusBar = new StatusBar(getWindow(), this::effectiveDark);
        backend = createBackend();
        if(android.os.Build.VERSION.SDK_INT>=33)getOnBackInvokedDispatcher().registerOnBackInvokedCallback(android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT,()->onBackPressed());
        services = new Services(this, backend.streamFiles(), state);
        if (services.isOAuthCallback(getIntent())) setIntent(new Intent(Intent.ACTION_MAIN));
        if (incomingSharesEnabled()) captureIncomingShare(getIntent(), state);
        shell = column(); shell.setBackgroundColor(background());
        shell.setOnApplyWindowInsetsListener((v, insets) -> {
            int bottom = insets.getSystemWindowInsetBottom();
            shell.setPadding(insets.getSystemWindowInsetLeft(), insets.getSystemWindowInsetTop(), insets.getSystemWindowInsetRight(), bottom);
            return insets;
        });
        bar = row(); shell.addView(bar);
        viewport = new FrameLayout(this); shell.addView(viewport, new LinearLayout.LayoutParams(-1, 0, 1));
        tabs = row(); shell.addView(tabs); setContentView(shell); systemBars();
        hasHinge = getPackageManager().hasSystemFeature(ScreenViewport.HINGE_FEATURE);
        screenViewport = currentViewport();
        getWindow().getDecorView().addOnLayoutChangeListener((v, left, top, right, bottom, oldLeft, oldTop, oldRight, oldBottom) -> {
            if (right - left != oldRight - oldLeft || bottom - top != oldBottom - oldTop) observeViewport();
        });
        viewport.addView(text("Opening app...", 18));
        pendingRoute = launchRoute(state);
        lifecycle.execute(() -> {
            try {
                BackendRuntime.acquire(backend,getFilesDir().getAbsolutePath()+"/app");
                backendAcquired = true;
                Map<String,String> caps = new LinkedHashMap<>();
                for(String name: new String[]{"navigation", "editor", "drafts", "share", "haptics", "sheets", "announcement", "presentation", "files", "sharing", "calendar", "live", "notifications", "privacy", "deviceinfo", "lifecycle"}) caps.put(name+"/v1", "available");
                List<String> audioOps = AudioObserver.operations(this, microphoneEnabled());
                caps.put("audio/v1", audioOps.isEmpty() ? "unavailable" : "available");
                caps.put("media-controls/v1", backgroundAudioEnabled() ? "available" : "unavailable");
                caps.put("open-url/v1", "available");
                caps.put("sectioned-list/v1", "available");
                caps.put("list-reorder/v1", "available");
                boolean appSettings = AppSettings.available(this);
                caps.put("app-settings/v1", appSettings ? "available" : "unavailable");
                caps.put("keep-awake/v1", "available");
                caps.put("repeating-notifications/v1", "available");
                caps.put("notification-actions/v1", "available");
                caps.put("browser/v1", Browser.available(this) ? "available" : "unavailable");
                caps.put(StatusBar.CAPABILITY, "available");
                caps.put("table/v1", "available");
                caps.put(Grids.CAPABILITY, "available");
                caps.put(VideoPlayer.CAPABILITY, "available");
                caps.put(RichText.CAPABILITY, "available");
                caps.put("view/v1", "available");
                caps.put("view-patch/v1", "available");
                caps.put("viewport/v1", "available");
                boolean storeReview = StoreReview.available(this);
                caps.put(StoreReview.CAPABILITY, storeReview ? "available" : "unavailable");
                caps.put("number-field/v1", "available");
                caps.put("secure-text-field/v1", "available");
                caps.put("slider/v1", "available");
                caps.put("progress/v1", "available");
                caps.put("text-to-speech/v1", Speech.canSpeak(this) ? "available" : "unavailable");
                caps.put("speech-policy/v1", "available");
                caps.put("speech-recognition/v1", microphoneEnabled() && (android.speech.SpeechRecognizer.isRecognitionAvailable(this) || Speech.hasLocalRecognizer(this)) ? "available" : "unavailable");
                caps.put("incoming-shares/v1", incomingSharesEnabled() ? "available" : "unavailable");
                caps.put("location/v1", locationEnabled() ? "available" : "unavailable");
                caps.put("secure-storage/v1", secureStorageEnabled() ? "available" : "unavailable");
                if(networkStatusEnabled() || localNetworkEnabled())caps.put("network/v1", "available");
                caps.put("widgets/v1", widgetsEnabled() ? "available" : "unavailable");
                caps.put("widget-actions/v1", widgetsEnabled() ? "available" : "unavailable");
                caps.put(QuickActions.CAPABILITY, QuickActions.available(this) ? "available" : "unavailable");
                caps.put("sign-in-with-apple/v1", "unavailable");
                boolean oauth = services.supportsOAuth();
                caps.put(OAuthLogin.CAPABILITY, oauth ? "available" : "unavailable");
                caps.put(ScreenOrientation.CAPABILITY, "available");
                caps.put("iap/v1", services.iapOperations().isEmpty() ? "unavailable" : "available");
                caps.put("push/v1", Push.available() ? "available" : "unavailable");
                List<String> clipboardModes = services.clipboardOperations();
                caps.put("clipboard/v1", clipboardModes.isEmpty() ? "unavailable" : "available");
                List<String> contactModes = Contacts.modes(this, contactsProviderEnabled());
                List<String> motionSensors = MotionSensors.available(this, stepsEnabled());
                caps.put("contacts/v1", contactModes.isEmpty() ? "unavailable" : "available");
                List<String> handoffs = SystemHandoff.operations(this);
                caps.put(SystemHandoff.CAPABILITY, handoffs.isEmpty() ? "unavailable" : "available");
                caps.put("scanner/v1", "unavailable");
                caps.put("ar/v1", "unavailable");
                caps.put("background-refresh/v1", backgroundRefreshEnabled() ? "available" : "unavailable");
                caps.put("background-jobs/v1", backgroundJobIDs().isEmpty() ? "unavailable" : "available");
                Extensions.Discovery extensions = Extensions.discover(this);
                caps.putAll(extensions.capabilities);
                boolean pickPhotos = "available".equals(extensions.capabilities.get(PhotoLibrary.CAPABILITY))
                        || "fallback".equals(extensions.capabilities.get(PhotoLibrary.CAPABILITY));
                boolean savePhotos = PhotoLibrary.saveAvailable();
                boolean pickMedia = services.supportsMediaPick();
                if (savePhotos || pickMedia) caps.put(PhotoLibrary.CAPABILITY, "available");
                else if (!caps.containsKey(PhotoLibrary.CAPABILITY)) caps.put(PhotoLibrary.CAPABILITY, "unavailable");
                caps.put("pdf-preview/v1", "available");
                boolean printAvailable = PdfPrint.available(this);
                caps.put("print/v1", printAvailable ? "available" : "unavailable");
                boolean bluetoothLE = BluetoothLE.available(this);
                caps.put(BluetoothLE.CAPABILITY, bluetoothLE ? "available" : "unavailable");
                boolean nfc = NfcReader.available(this);
                caps.put(NfcReader.CAPABILITY, nfc ? "available" : "unavailable");
                Map<String,List<String>> operations = extensions.operations;
                operations.put("navigation/v1", Arrays.asList("deferred-open", "replace"));
                List<String> photoOperations = PhotoLibrary.mergeOperations(
                        operations.get(PhotoLibrary.CAPABILITY), pickPhotos, savePhotos, pickMedia);
                if (!photoOperations.isEmpty()) operations.put(PhotoLibrary.CAPABILITY, photoOperations);
                if (printAvailable) operations.put("print/v1", Collections.singletonList("pdf"));
                if (appSettings) operations.put("app-settings/v1", Collections.singletonList(AppSettings.OPEN_APP));
                if (backgroundAudioEnabled()) operations.put("media-controls/v1", MediaControls.operations());
                operations.put(StatusBar.CAPABILITY, StatusBar.operations());
                operations.put("notifications/v1", Arrays.asList("status", "schedule", "cancel", "inline-reply", "badge-count", "attachment"));
                if (!audioOps.isEmpty()) operations.put("audio/v1", audioOps);
                operations.put(VideoPlayer.CAPABILITY, VideoPlayer.operations(this, pictureInPictureEnabled()));
                if (storeReview) operations.put(StoreReview.CAPABILITY, StoreReview.operations());
                else operations.remove(StoreReview.CAPABILITY);
                if (bluetoothLE) operations.put(BluetoothLE.CAPABILITY, BluetoothLE.operations());
                else operations.remove(BluetoothLE.CAPABILITY);
                if (nfc) operations.put(NfcReader.CAPABILITY, NfcReader.operations());
                else operations.remove(NfcReader.CAPABILITY);
                if (!contactModes.isEmpty()) operations.put("contacts/v1", contactModes);
                if (!handoffs.isEmpty()) operations.put(SystemHandoff.CAPABILITY, handoffs);
                if (!clipboardModes.isEmpty()) operations.put("clipboard/v1", clipboardModes);
                if (oauth) operations.put(OAuthLogin.CAPABILITY, Collections.singletonList(OAuthLogin.OPERATION));
                operations.put(ScreenOrientation.CAPABILITY, ScreenOrientation.operations());
                operations.put("calendar/v1", calendarProviderEnabled()
                    ? Arrays.asList("edit", "status", "read", "calendars", "add", "update", "delete")
                    : Collections.singletonList("edit"));
                if (!services.iapOperations().isEmpty()) operations.put("iap/v1", services.iapOperations());
                List<String> networkOperations = new ArrayList<>();
                if (networkStatusEnabled()) Collections.addAll(networkOperations, "status", "observe");
                if (localNetworkEnabled()) networkOperations.add("request-local-access");
                if (!networkOperations.isEmpty()) operations.put("network/v1", networkOperations);
                boolean geofences = locationEnabled() && geofencesEnabled() && Geofences.available(this);
                boolean backgroundLocation = locationEnabled() && backgroundLocationEnabled() && BackgroundLocation.available(this);
                if (locationEnabled()) {
                    List<String> locOps = new ArrayList<>(Arrays.asList("status", "authorize", "current", "track"));
                    if (geofences) {
                        locOps.addAll(Arrays.asList(Geofences.REGISTER, Geofences.REMOVE, Geofences.LIST, Geofences.OBSERVE));
                    }
                    if (backgroundLocation) {
                        locOps.addAll(BackgroundLocation.operations());
                    }
                    operations.put("location/v1", locOps);
                }
                operations.put("deviceinfo/v1", ThermalStatus.available(this)
                        ? Arrays.asList("info", "battery", "locale", "observe-battery", "observe-locale", "thermal", "observe-thermal")
                        : Arrays.asList("info", "battery", "locale", "observe-battery", "observe-locale"));
                operations.put("keep-awake/v1", Collections.singletonList("set"));
                caps.put(WindowBrightness.CAPABILITY, "available");
                operations.put(WindowBrightness.CAPABILITY, Arrays.asList(WindowBrightness.SET, WindowBrightness.RESET));
                if (!motionSensors.isEmpty()) {
                    caps.put(MotionSensors.CAPABILITY, "available");
                    operations.put(MotionSensors.CAPABILITY, motionSensors);
                }
                if (services.supportsFileStreams()) {
                    List<String> fileOps = new ArrayList<>();
                    fileOps.add("stream");
                    if (services.supportsDocumentScan()) fileOps.add("scan-document");
                    if (services.supportsDocumentBookmarks()) fileOps.add(DocumentBookmarks.OPERATION);
                    if (services.supportsMultiImport()) fileOps.add(MultiImport.OPERATION);
                    if (services.supportsFolderImport()) fileOps.add(FolderImport.OPERATION);
                    operations.put("files/v1", fileOps);
                }
                operations.put(StreamShare.CAPABILITY, services.sharingOperations());
                applyPasskeySupport(caps, operations);
                JSONObject reply = connect(caps, operations);
                if (reply.has("error")) throw new IllegalStateException(reply.optJSONObject("error").optString("message"));
                connection = reply.getString("connection");
                // Older runtimes can echo navigation operations but reject open.retaining.
                retainingOpen = Boolean.TRUE.equals(reply.opt("retainingOpen"));
                eventSource = reply.optBoolean("appEvents");
                JSONObject contract = reply.optJSONObject("contract");
                JSONObject acceptedCapabilities = contract == null ? null : contract.optJSONObject("capabilities");
                viewportEnabled = acceptedCapabilities != null && "available".equals(acceptedCapabilities.optString(ScreenViewport.CAPABILITY));
                JSONObject acceptedOperations = contract == null ? null : contract.optJSONObject("operations");
                JSONArray network = acceptedOperations == null ? null : acceptedOperations.optJSONArray("network/v1");
                JSONArray deviceInfo = acceptedOperations == null ? null : acceptedOperations.optJSONArray("deviceinfo/v1");
                boolean canObserveNetwork = eventSource && networkStatusEnabled() && hasOperation(network, "observe");
                boolean canObserveBattery = eventSource && hasOperation(deviceInfo, "observe-battery");
                boolean canObserveThermal = eventSource && reply.optBoolean("thermalEvents") && hasOperation(deviceInfo, "observe-thermal");
                boolean canObserveLocale = eventSource && hasOperation(deviceInfo, "observe-locale");
                JSONArray audio = acceptedOperations == null ? null : acceptedOperations.optJSONArray(AudioObserver.CAPABILITY);
                boolean canObserveAudioRoute = eventSource && reply.optBoolean("audioEvents") && hasOperation(audio, AudioObserver.OBSERVE_ROUTE);
                boolean canObserveAudioInterruptions = eventSource && reply.optBoolean("audioEvents") && hasOperation(audio, AudioObserver.OBSERVE_INTERRUPTIONS);
                JSONArray locationOps = acceptedOperations == null ? null : acceptedOperations.optJSONArray("location/v1");
                boolean canObserveGeofences = eventSource && reply.optBoolean("geofenceEvents") && geofences && hasOperation(locationOps, Geofences.OBSERVE);
                boolean canObserveBackgroundLocation = eventSource && reply.optBoolean("backgroundLocationEvents")
                        && backgroundLocation && hasOperation(locationOps, BackgroundLocation.OBSERVE);
                JSONArray mediaControlsOps = acceptedOperations == null ? null : acceptedOperations.optJSONArray("media-controls/v1");
                boolean canObserveMediaControls = eventSource && backgroundAudioEnabled()
                        && reply.optBoolean("mediaControlEvents")
                        && hasOperation(mediaControlsOps, MediaControls.OBSERVE_CONTROLS);
                JSONArray videoOps = acceptedOperations == null ? null : acceptedOperations.optJSONArray(VideoPlayer.CAPABILITY);
                boolean canUseVideoPip = VideoPlayer.supportsPictureInPicture(this, pictureInPictureEnabled())
                        && hasOperation(videoOps, VideoPlayer.PICTURE_IN_PICTURE);
                JSONArray motion = acceptedOperations == null ? null : acceptedOperations.optJSONArray(MotionSensors.CAPABILITY);
                boolean hasAccelerometer = hasOperation(motion, MotionSensors.ACCELEROMETER);
                boolean hasGyroscope = hasOperation(motion, MotionSensors.GYROSCOPE);
                boolean hasCompass = hasOperation(motion, MotionSensors.COMPASS);
                boolean hasBarometer = hasOperation(motion, MotionSensors.BAROMETER);
                boolean hasSteps = stepsEnabled() && hasOperation(motion, MotionSensors.STEPS);
                main.post(() -> {
                    if (destroyed) return;
                    videoPictureInPictureAllowed = canUseVideoPip;
                    if (eventSource) {
                        MotionEventRelay motionEvents = hasAccelerometer || hasGyroscope || hasCompass || hasBarometer || hasSteps
                                ? new MotionEventRelay(connection, this::command, main::post, snapshots, motionWaits,
                                        hasAccelerometer ? sample -> MotionSensors.observe(this, main, Sensor.TYPE_ACCELEROMETER, sample) : null,
                                        hasGyroscope ? sample -> MotionSensors.observe(this, main, Sensor.TYPE_GYROSCOPE, sample) : null,
                                        hasCompass ? sample -> MotionSensors.observeCompass(this, main, sample) : null,
                                        hasBarometer ? sample -> MotionSensors.observeBarometer(this, main, sample) : null,
                                        hasSteps ? sample -> MotionSensors.observeSteps(this, main, sample, this::requestStepPermission) : null)
                                : null;
                        Geofences.Relay geofenceRelay = canObserveGeofences
                                ? new Geofences.Relay(this, connection, this::command, main::post, snapshots, geofenceWaits)
                                : null;
                        if (geofenceRelay != null) {
                            services.setGeofenceRelay(geofenceRelay);
                            geofenceRelay.foreground(foreground);
                        }
                        events = new AppEventRelay(connection, this::command, main::post, eventControl, eventWaits,
                                canObserveNetwork ? changed -> NetworkStatus.observe(this, main, changed) : null,
                                canObserveBattery ? changed -> DeviceInfo.observeBattery(this, changed) : null,
                                canObserveThermal ? changed -> ThermalStatus.observe(this, changed) : null,
                                canObserveLocale ? deviceLocale::observe : null, motionEvents, audioWaits,
                                canObserveAudioRoute ? changed -> AudioObserver.observeRoute(this, main, changed) : null,
                                canObserveAudioInterruptions ? changed -> AudioObserver.observeInterruptions(this, main, changed) : null, geofenceRelay);
                        events.audioVisibility(foreground);
                        events.motionVisibility(foreground && hasWindowFocus());
                        events.visibility(appVisible);
                        if (canObserveMediaControls) {
                            mediaControlsEvents = new MediaControls.EventRelay(connection, this::command, main::post, snapshots, mediaControlsWaits,
                                    services.mediaControls, reply.optBoolean("mediaControlsUpdates"));
                            mediaControlsEvents.start();
                        }
                        if (canObserveBackgroundLocation) {
                            backgroundLocationEvents = new BackgroundLocation.EventRelay(connection, this::command, main::post, snapshots, backgroundLocationWaits);
                            backgroundLocationEvents.start();
                        }
                    }
                    started = true;
                    acceptsReplies = eventSource && acceptedOperations != null
                            && hasOperation(acceptedOperations.optJSONArray("notifications/v1"), "inline-reply");
                    flushNotificationReplies();
                    String route = pendingRoute;
                    pendingRoute = "";
                    open(route.isEmpty()?backend.root():route, new LinkedHashMap<>(), "root", null);
                });
            } catch (Exception e) { main.post(() -> failure("The app could not start.",e)); }
        });
    }

    @Override protected void onStart() {
        super.onStart();
        appVisible = true;
        if (events != null) events.visibility(true);
    }

    @Override protected void onStop() {
        appVisible = false;
        departPermissionScreen();
        if (inPictureInPictureMode || pipOwner != null) {
            handlePictureInPictureModeChanged(false);
        }
        if (current != null) current.suspend(false);
        pdfPreviews.closeActive();
        services.stopped();
        if (events != null) events.visibility(false);
        super.onStop();
    }

    @Override protected void onResume() {
        super.onResume();
        foreground=true;
        maintainGeofences();
        keepAwake.resume();
        if (events != null) { events.audioVisibility(true); events.motionVisibility(hasWindowFocus()); }
        services.resume();
        reopenLocked();
        if(current!=null){
            Frame frame=current;
            frame.recovered=false;
            if(frame.deferredResponse!=null)applyDeferred(frame);
            if(current!=null)current.resumeComponents();
            if(!frame.busy)watch(frame);
        }
        resumePermissionScreen();
    }

    private void maintainGeofences() {
        if (locationEnabled() && geofencesEnabled()) {
            snapshots.execute(() -> Geofences.pruneHistory(this, System.currentTimeMillis()));
            main.postDelayed(geofenceMaintenance, TimeUnit.HOURS.toMillis(1));
        } else {
            snapshots.execute(() -> Geofences.clearAll(this));
        }
    }

    @Override public void onConfigurationChanged(Configuration configuration) {
        super.onConfigurationChanged(configuration);
        deviceLocale.configurationChanged();
        setTheme(dark() ? android.R.style.Theme_Material_NoActionBar : android.R.style.Theme_Material_Light_NoActionBar);
        shell.setBackgroundColor(background());
        appearance.refresh();
        if (current != null && current.modal) {
            syncDisplayRoot(current);
        } else {
            systemBars();
        }
        // Keep the mounted editor controls, including focus and selection.
        for (ArrayList<Frame> stack : stacks.values()) for (Frame frame : stack) frame.update();
        toolbar();
        observeViewport();
    }
    private ScreenViewport currentViewport() {
        return ScreenViewport.of(getWindow().getDecorView(), getResources().getConfiguration(), getResources().getDisplayMetrics(), hasHinge);
    }
    /** Schedules a viewport report when the window's whole-dp size, density or device class changed. */
    private void observeViewport() {
        ScreenViewport next = currentViewport();
        if (destroyed || next == null || next.equals(screenViewport)) return;
        screenViewport = next;
        main.removeCallbacks(viewportReport);
        main.postDelayed(viewportReport, ScreenViewport.SETTLE_MILLIS);
    }
    /** A view screen reads its patch for the new size in place; otherwise Go keeps the size for the next render. */
    private void sendViewport() {
        ScreenViewport next = screenViewport;
        if (destroyed || !viewportEnabled || connection.isEmpty() || next == null || next.equals(reportedViewport)) return;
        reportedViewport = next;
        Frame f = current;
        if (f != null && foreground && !navigationPending && !f.busy && !f.retired && !f.instance.isEmpty()
                && tryRefreshView(f, f.screen.optString("route"), new LinkedHashMap<>(f.values), f.instance, f.revision, privacyGeneration, next.wire())) {
            return;
        }
        shortCall(JSON.object("kind", "viewport", "connection", connection, "viewport", next.wire()), reply -> {});
    }
    JSONObject activeTheme() {
        if (buildingTheme != null) return buildingTheme;
        return current != null && current.screen != null ? current.screen.optJSONObject("theme") : null;
    }
    boolean hasThemeSolidBackground() {
        JSONObject theme = activeTheme();
        if (theme == null) return false;
        JSONObject bg = theme.optJSONObject("background");
        return bg != null && !bg.optString("solidHex", "").isEmpty();
    }
    static boolean isDarkColor(int color) {
        double r = Color.red(color) / 255.0;
        double g = Color.green(color) / 255.0;
        double b = Color.blue(color) / 255.0;
        return (0.2126 * r + 0.7152 * g + 0.0722 * b) < 0.5;
    }
    static double linearizeChannel(int channel) {
        double s = Math.max(0.0, Math.min(1.0, channel / 255.0));
        return s <= 0.04045 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
    }
    static double relativeLuminance(int color) {
        return 0.2126 * linearizeChannel(Color.red(color))
                + 0.7152 * linearizeChannel(Color.green(color))
                + 0.0722 * linearizeChannel(Color.blue(color));
    }
    static double contrastRatio(int a, int b) {
        double la = relativeLuminance(a);
        double lb = relativeLuminance(b);
        double hi = Math.max(la, lb);
        double lo = Math.min(la, lb);
        return (hi + 0.05) / (lo + 0.05);
    }
    static int onAccentColor(int accent) {
        return contrastRatio(accent, 0xffffffff) >= contrastRatio(accent, 0xff1c1917)
                ? 0xffffffff : 0xff1c1917;
    }
    static int blendColor(int base, int overlay, float ratio) {
        float t = Math.max(0f, Math.min(1f, ratio));
        int a = Color.alpha(base);
        int r = Math.round(Color.red(base) + (Color.red(overlay) - Color.red(base)) * t);
        int g = Math.round(Color.green(base) + (Color.green(overlay) - Color.green(base)) * t);
        int b = Math.round(Color.blue(base) + (Color.blue(overlay) - Color.blue(base)) * t);
        return Color.argb(a, Math.max(0, Math.min(255, r)), Math.max(0, Math.min(255, g)), Math.max(0, Math.min(255, b)));
    }
    static boolean isDocumentProseField(JSONObject form, JSONObject field) {
        if (form == null || field == null) return false;
        if (!"document".equals(form.optString("style"))) return false;
        String fieldStyle = field.optString("style");
        if ("detail".equals(fieldStyle)) return false;
        return "multiline".equals(field.optString("kind")) || "title".equals(fieldStyle) || "body".equals(fieldStyle);
    }
    static List<JSONObject> filterComboboxOptions(JSONArray options, String query) {
        List<JSONObject> matches = new ArrayList<>();
        if (options == null) return matches;
        String needle = query == null ? "" : query.trim().toLowerCase(Locale.ROOT);
        for (int i = 0; i < options.length(); i++) {
            JSONObject opt = options.optJSONObject(i);
            if (opt == null) continue;
            if (needle.isEmpty()) {
                matches.add(opt);
                continue;
            }
            String lbl = opt.optString("label", "").toLowerCase(Locale.ROOT);
            String val = opt.optString("value", "").toLowerCase(Locale.ROOT);
            if (lbl.contains(needle) || val.contains(needle)) {
                matches.add(opt);
            }
        }
        return matches;
    }
    static boolean canClearCombobox(JSONObject field, String currentValue) {
        return field != null && !field.optBoolean("required") && currentValue != null && !currentValue.isEmpty();
    }
    static String comboboxOptionDescription(String label, boolean selected) {
        String base = label == null ? "" : label;
        return selected ? base + ", selected" : base;
    }
    static String pickerDisplayLabel(JSONObject field, String value) {
        if (field == null) return value == null ? "" : value;
        JSONArray options = field.optJSONArray("options");
        String current = value == null ? "" : value;
        if (options != null) {
            for (int i = 0; i < options.length(); i++) {
                JSONObject o = options.optJSONObject(i);
                if (o != null && o.optString("value").equals(current)) {
                    return o.optString("label");
                }
            }
        }
        if (current.isEmpty()) {
            String placeholder = field.optString("placeholder", "");
            return placeholder.isEmpty() ? "Choose…" : placeholder;
        }
        return current;
    }
    static int adjustColorBrightness(int color, float delta) {
        int a = Color.alpha(color);
        int r = Color.red(color), g = Color.green(color), b = Color.blue(color);
        if (delta >= 0f) {
            float t = Math.min(1f, delta);
            r = Math.round(r + (255 - r) * t);
            g = Math.round(g + (255 - g) * t);
            b = Math.round(b + (255 - b) * t);
        } else {
            float factor = Math.max(0f, 1f + delta);
            r = Math.round(r * factor);
            g = Math.round(g * factor);
            b = Math.round(b * factor);
        }
        return Color.argb(a, Math.max(0, Math.min(255, r)), Math.max(0, Math.min(255, g)), Math.max(0, Math.min(255, b)));
    }
    boolean effectiveDark() {
        JSONObject theme = activeTheme();
        if (theme != null) {
            String app = theme.optString("appearance", "");
            if ("dark".equals(app)) return true;
            if ("light".equals(app)) return false;
            JSONObject bg = theme.optJSONObject("background");
            if (bg != null) {
                String hex = bg.optString("solidHex", "");
                if (!hex.isEmpty()) {
                    int color = ViewTree.parseColorHex(hex, 0);
                    if (color != 0) return isDarkColor(color);
                }
            }
        }
        return dark();
    }
    private static boolean isFullBleed(JSONObject screen) {
        JSONObject theme = screen == null ? null : screen.optJSONObject("theme");
        return theme != null && theme.optBoolean("fullBleed", false);
    }
    private static boolean isViewOnlyScreen(JSONObject screen) {
        return screen != null && screen.has("view")
                && !screen.has("form") && !screen.has("list")
                && !screen.has("table") && !screen.has("grid")
                && !screen.has("richText") && screen.optString("text").isEmpty()
                && !screen.optBoolean("largeTitle") && screen.optString("prompt").isEmpty();
    }
    private static boolean isFullBleedViewOnly(JSONObject screen) {
        return isFullBleed(screen) && isViewOnlyScreen(screen);
    }
    private int themeBackgroundColor(JSONObject theme, int fallback) {
        if (theme == null) return fallback;
        JSONObject bg = theme.optJSONObject("background");
        if (bg == null) return fallback;
        String hex = bg.optString("solidHex", "");
        if (hex.isEmpty()) {
            JSONObject grad = bg.optJSONObject("gradient");
            JSONArray stops = grad == null ? null : grad.optJSONArray("stops");
            if (stops != null && stops.length() > 0 && stops.optJSONObject(0) != null) {
                hex = stops.optJSONObject(0).optString("colorHex", "");
            }
        }
        if (hex.isEmpty()) return fallback;
        return ViewTree.parseColorHex(hex, fallback);
    }
    private void applyScreenTheme(Frame f) {
        JSONObject previousTheme = buildingTheme;
        buildingTheme = f == null || f.screen == null ? null : f.screen.optJSONObject("theme");
        try {
            int bg = themeBackgroundColor(buildingTheme, effectiveDark() ? 0xff1b1a17 : 0xfff7f5ef);
            shell.setBackgroundColor(bg);
            getWindow().setStatusBarColor(bg);
            getWindow().setNavigationBarColor(bg);
            appearance.refresh(shell);
            if (f != null && f.composerBar != null) {
                f.composerBar.setBackgroundColor(bg);
                if (f.composerDivider != null) f.composerDivider.setBackgroundColor(appearance.border());
                f.refreshComposerTheme();
            }
            if (f != null && f.viewTree != null) f.viewTree.refreshTheme();
            statusBar.themeChanged();
        } finally {
            buildingTheme = previousTheme;
        }
    }
    private void applyModalScreenTheme(Frame frame) {
        if (frame == null) return;
        JSONObject previousTheme = buildingTheme;
        buildingTheme = frame.screen == null ? null : frame.screen.optJSONObject("theme");
        try {
            int bg = themeBackgroundColor(buildingTheme, effectiveDark() ? 0xff1b1a17 : 0xfff7f5ef);
            if (frame.modalBody != null) {
                frame.modalBody.setBackgroundColor(bg);
            }
            View modalScope = frame.modalBody != null ? frame.modalBody : frame.displayRoot();
            if (modalScope != null) {
                appearance.refresh(modalScope);
            }
            if (frame.composerBar != null) {
                frame.composerBar.setBackgroundColor(bg);
                if (frame.composerDivider != null) frame.composerDivider.setBackgroundColor(appearance.border());
                frame.refreshComposerTheme();
            }
            if (frame.viewTree != null) frame.viewTree.refreshTheme();
        } finally {
            buildingTheme = previousTheme;
        }
    }
    private void systemBars() {
        applyScreenTheme(current);
    }
    String statusBarAppearance(String operation, boolean admittedAction) {
        return statusBar.run(operation, admittedAction);
    }
    @Override public void onWindowFocusChanged(boolean focused) {
        if (!focused && current != null && !current.modal) clipboardGeneration++;
        super.onWindowFocusChanged(focused);
        if (!focused && services != null) services.brightness.invalidate();
        if (events != null) events.motionVisibility(foreground && focused);
    }

    @Override public void onTopResumedActivityChanged(boolean topResumed) {
        super.onTopResumedActivityChanged(topResumed);
        this.topResumed = topResumed;
        if (!topResumed) releaseOrientation();
        if (!topResumed) endForegroundScreen();
        else resumePermissionScreen();
    }

    private void endForegroundScreen() {
        foregroundGeneration++;
        statusBar.clearOverride();
        endExtensionScope();
        if (services != null) services.foregroundScreenLost();
    }

    private void endExtensionScope() {
        Extensions.ForegroundScope previous = extensionScope;
        extensionScope = null;
        if (previous != null) previous.end();
    }

    Extensions.ForegroundScope foregroundExtensionScope(Object owner) {
        if (destroyed || current == null || owner != current || current.retired || !orientationForeground(current)) return null;
        if (extensionScope == null) {
            if (permissionReturn == null) permissionReturn = new Extensions.PermissionReturn();
            extensionScope = new Extensions.ForegroundScope(permissionReturn);
            permissionReturn.resume(extensionScope);
        }
        return extensionScope;
    }

    private void resumePermissionScreen() {
        if (permissionReturn != null && !isFinishing()) foregroundExtensionScope(current);
    }

    private void departPermissionScreen() {
        Extensions.PermissionReturn previous = permissionReturn;
        permissionReturn = null;
        if (previous != null) previous.depart();
    }

    private boolean orientationForeground(Frame frame) {
        return frame == current && foreground && (android.os.Build.VERSION.SDK_INT < 29 || topResumed);
    }

    boolean ownsForegroundFileTask(Object owner) {
        return foreground && !destroyed && !isFinishing() && current != null && current == owner && !current.retired;
    }

    String requestOrientation(String operation, long lease) {
        return orientation.run(operation, lease);
    }

    private void releaseOrientation() {
        try { orientation.release(); }
        catch (RuntimeException e) { Log.w("gofastr-native", "Could not restore the app orientation preference", e); }
    }

    @Override protected void onPause() {
        clipboardGeneration++;
        keepAwake.pause();
        leftSinceAction=true;
        foreground=false;
        main.removeCallbacks(geofenceMaintenance);
        endForegroundScreen();
        releaseOrientation();
        services.brightness.invalidate();
        if (events != null) { events.audioVisibility(false); events.motionVisibility(false); }
        stopWatch(); pdfPreviews.closeActive(); if(current!=null)current.suspend(); checkpoint(current, null); services.pause();
        lockProtectedFrames();
        super.onPause();
    }
    @Override protected void onSaveInstanceState(Bundle state) {
        services.save(state);
        if(getIntent()!=null && getIntent().hasExtra(IncomingShares.TOKEN)) state.putString(IncomingShares.TOKEN, getIntent().getStringExtra(IncomingShares.TOKEN));
        if(current!=null) { JSONObject protection=current.screen.optJSONObject("protection");state.putString("route",protection==null?current.screen.optString("route"):protection.optString("lockRoute")); }
        checkpoint(current, null); super.onSaveInstanceState(state);
    }

    boolean isActivityInPictureInPictureMode() {
        if (inPictureInPictureMode) return true;
        if (android.os.Build.VERSION.SDK_INT >= 26) {
            return isInPictureInPictureMode();
        }
        return false;
    }

    boolean isFrameVideoEligibleForPictureInPicture(Frame frame, VideoPlayer player) {
        return !destroyed && !isFinishing() && videoPictureInPictureAllowed
                && frame != null && frame == current && !frame.retired && !frame.modal
                && (frame.screen == null || frame.screen.optJSONObject("protection") == null)
                && player != null && frame.video == player && player.isPictureInPictureEligible();
    }

    boolean shouldPreserveVideoForPictureInPicture(Frame frame) {
        return frame != null && frame.video != null && frame.video == pipOwner
                && isActivityInPictureInPictureMode()
                && isFrameVideoEligibleForPictureInPicture(frame, frame.video);
    }

    boolean enterVideoPictureInPicture(VideoPlayer player, int videoWidth, int videoHeight) {
        if (!foreground || android.os.Build.VERSION.SDK_INT < 26) {
            return false;
        }
        if (!isFrameVideoEligibleForPictureInPicture(current, player)) {
            return false;
        }
        if (pipOwner != null && pipOwner != player) {
            return false;
        }
        pipOwner = player;
        pipFrame = current;
        try {
            boolean entered = VideoPlayer.Api26.enterPictureInPicture(this, videoWidth, videoHeight);
            if (!entered && pipOwner == player && !inPictureInPictureMode) {
                pipOwner = null;
                pipFrame = null;
            }
            return entered;
        } catch (IllegalStateException | SecurityException | UnsupportedOperationException | IllegalArgumentException ignored) {
            if (pipOwner == player && !inPictureInPictureMode) {
                pipOwner = null;
                pipFrame = null;
            }
            return false;
        }
    }

    void clearVideoPictureInPictureOwner(VideoPlayer player) {
        if (player == null) return;
        if (pipOwner == player) {
            Frame ownerFrame = pipFrame;
            pipOwner = null;
            pipFrame = null;
            if (ownerFrame != null) {
                ownerFrame.exitPictureInPictureLayout(player);
            }
            if (!player.isReleased()) {
                player.setPictureInPictureMode(false);
            }
        }
    }

    @Override public void onPictureInPictureModeChanged(boolean isInPictureInPictureMode, Configuration newConfig) {
        super.onPictureInPictureModeChanged(isInPictureInPictureMode, newConfig);
        handlePictureInPictureModeChanged(isInPictureInPictureMode);
    }

    void handlePictureInPictureModeChanged(boolean entering) {
        inPictureInPictureMode = entering;
        if (entering) {
            if (bar != null) bar.setVisibility(View.GONE);
            if (tabs != null) tabs.setVisibility(View.GONE);
            if (current != null && current.composerBar != null) current.composerBar.setVisibility(View.GONE);
            VideoPlayer target = pipOwner != null ? pipOwner : (current != null ? current.video : null);
            if (isFrameVideoEligibleForPictureInPicture(current, target)) {
                if (pipFrame != null && pipFrame != current) {
                    pipFrame.exitPictureInPictureLayout(pipOwner);
                }
                pipOwner = target;
                pipFrame = current;
                current.enterPictureInPictureLayout(target);
                target.setPictureInPictureMode(true);
            } else {
                VideoPlayer previousOwner = pipOwner;
                Frame previousFrame = pipFrame;
                pipOwner = null;
                pipFrame = null;
                if (previousFrame != null) {
                    previousFrame.exitPictureInPictureLayout(previousOwner);
                }
                if (previousOwner != null && !previousOwner.isReleased()) {
                    previousOwner.setPictureInPictureMode(false);
                }
            }
        } else {
            VideoPlayer owner = pipOwner;
            Frame ownerFrame = pipFrame;
            pipOwner = null;
            pipFrame = null;
            if (ownerFrame != null) {
                ownerFrame.exitPictureInPictureLayout(owner);
            }
            if (current != null && current != ownerFrame && current.pipIsolated) {
                current.exitPictureInPictureLayout(current.video);
            }
            if (owner != null && !owner.isReleased()) {
                owner.setPictureInPictureMode(false);
            }
            if (current != null && current.video != null && current.video != owner && !current.video.isReleased()) {
                current.video.setPictureInPictureMode(false);
            }
            if (bar != null) bar.setVisibility(View.VISIBLE);
            if (current != null && current.composerBar != null) current.composerBar.setVisibility(View.VISIBLE);
            toolbar();
        }
    }

    private void lockProtectedFrames() {
        boolean found=false;
        for(ArrayList<Frame> frames:stacks.values()) {
            Iterator<Frame> iterator=frames.iterator();
            while(iterator.hasNext()) {
                Frame frame=iterator.next();
                JSONObject protection=frame.screen.optJSONObject("protection");
                if(protection==null)continue;
                found=true;
                if(frame==current)lockedDestination=protection.optString("lockRoute");
                if(frame==presentationOwner) dismissPresentation(presentation);
                frame.retired=true;frame.updating=true;frame.dispose();
                for(View control:frame.controls.values())if(control instanceof EditText)((EditText)control).setText("");
                frame.richText.clear(frame.richTextView);frame.richTextView=null;
                frame.controls.clear();frame.fieldErrors.clear();frame.panels.clear();frame.values.clear();frame.secureValues.clear();frame.secureRevisions.clear();frame.editor=null;frame.tableView=null;
                frame.deferredResponse=null;frame.deferredReply=null;
                frame.screen=JSON.object("route",protection.optString("lockRoute"),"title","Locked","text","Protected note locked.");
                frame.content.removeAllViews();iterator.remove();
            }
        }
        if(!found)return;
        privacyGeneration++;cancelOpen();privacyLockPending=true;
        if(current!=null && current.retired) {
            pdfPreviews.closeActive();
            services.cancelOAuth();
            services.cancelPasskeys();
            services.cancelDocumentScan();
            services.cancelContacts();
            services.cancelPrint();
            services.cancelStreamShare();
            ArrayList<Frame> frames=stack();
            current=null;viewport.removeAllViews();
            if(!frames.isEmpty())show(frames.get(frames.size()-1));
        }
        JSONObject request=JSON.object("kind","lock","connection",connection);
        shortCall(request,reply->{privacyLockPending=false;if(error(reply,current))return;reopenLocked();});
    }

    private void dismissPresentation(AlertDialog dialog) {
        if(dialog==null || presentation!=dialog)return;
        presentation=null;
        presentationOwner=null;
        dialog.setOnCancelListener(null);
        dialog.dismiss();
    }

    private void reopenLocked() {
        if(!foreground || privacyLockPending || lockedDestination.isEmpty() || !started)return;
        String route=lockedDestination;lockedDestination="";
        if(current==null || !current.screen.optString("route").equals(route))open(route,new LinkedHashMap<>(),"push",null);
        else refresh(current);
    }
    @Override protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        if (services.isOAuthCallback(intent)) return;
        setIntent(intent); String route=launchRoute(null);
        if (incomingSharesEnabled()) captureIncomingShare(intent, null);
        if(!route.isEmpty()) { if(current!=null) navigate(route); else pendingRoute=route; }
    }
    private String launchRoute(Bundle state) {
        Intent intent = getIntent();
        if (intent != null && (intent.getBooleanExtra("gofastr.reminder", false) || intent.getBooleanExtra("gofastr.push", false))) {
            // Drop the activity's copy, including RemoteInput clip data, even on restore.
            setIntent(new Intent(Intent.ACTION_MAIN));
            if ((intent.getFlags() & Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY) != 0) intent = null;
        }
        return state != null && state.containsKey("route") ? state.getString("route", "") : routeFrom(intent);
    }
    private void captureIncomingShare(Intent intent, Bundle state) {
        if(intent==null)return;
        if(state!=null && state.containsKey(IncomingShares.TOKEN))intent.putExtra(IncomingShares.TOKEN,state.getString(IncomingShares.TOKEN));
        IncomingShares.capture(this,intent,outcome -> {
            if(destroyed)return;
            if("completed".equals(outcome.optString("status"))){
                if(getIntent()==intent){intent.setAction(Intent.ACTION_MAIN);intent.removeExtra(Intent.EXTRA_STREAM);intent.removeExtra(Intent.EXTRA_TEXT);intent.setClipData(null);}
                if(current!=null)current.status("Shared content received.");
            }else if(current!=null)current.status("The shared content could not be received.");
        });
    }
    private void flushNotificationReplies() {
        if (!started) return;
        while (!pendingReplies.isEmpty()) {
            JSONObject event = pendingReplies.removeFirst();
            if (!acceptsReplies) continue;
            eventControl.execute(() -> {
                try {
                    command(JSON.object("kind", "notification-reply", "connection", connection, "notificationReply", event));
                } catch (Exception ignored) {
                    // Delivery is uncertain. Never retry or log reply text.
                }
            });
        }
    }

    private String reminderRoute(Intent intent) {
        if (intent.getBooleanExtra(ReminderReceiver.REPLY, false)) {
            JSONObject reply = ReminderReceiver.takeReply(this, intent);
            if (reply == null) return "";
            if (pendingReplies.size() == 64) pendingReplies.removeFirst();
            pendingReplies.addLast(reply);
            flushNotificationReplies();
            return localRoute(reply.optString("route"));
        }
        String route = ReminderReceiver.tapRoute(this, intent);
        if (route == null) return "";
        ReminderReceiver.dismissNotification(this, intent);
        return localRoute(route);
    }

    private String routeFrom(Intent intent) {
        if(intent==null) return "";
        if(intent.hasExtra(HomeWidget.ACTION_ID_EXTRA)) return "";
        if(HomeWidget.OPEN_ACTION.equals(intent.getAction())) return widgetsEnabled() ? HomeWidget.actionRoute(this, intent) : "";
        if(QuickActions.OPEN_ACTION.equals(intent.getAction())) return QuickActions.actionRoute(this, intent);
        if(intent.getBooleanExtra("gofastr.reminder", false)) {
            return reminderRoute(intent);
        }
        if(intent.getBooleanExtra("gofastr.push", false)) return localRoute(intent.getStringExtra("route"));
        if(!Intent.ACTION_VIEW.equals(intent.getAction()))return "";
        android.net.Uri uri=intent.getData();
        if(uri==null) return "";
        if("https".equals(uri.getScheme()) || "http".equals(uri.getScheme())) return localRoute(WebLinks.route(uri.toString(), appLinkHosts()));
        if(urlScheme().isEmpty() || !urlScheme().equals(uri.getScheme()) || uri.getFragment()!=null) return "";
        String route=(uri.getHost()==null?"":"/"+uri.getHost())+(uri.getEncodedPath()==null?"":uri.getEncodedPath());
        if(uri.getEncodedQuery()!=null) route+="?"+uri.getEncodedQuery();
        return localRoute(route);
    }
    private String localRoute(String route) {
        if(route==null || !route.startsWith("/") || route.startsWith("//") || route.contains("\\") || route.contains("#") || route.length()>4096) return "";
        return route;
    }
    @Override protected void onDestroy() {
        clipboardGeneration++;
        keepAwake.dispose();
        pdfPreviews.closeActive();
        destroyed=true; stopWatch();
        statusBar.clearOverride();
        endExtensionScope();
        departPermissionScreen();
        releaseOrientation();
        cancelOpen();
        inPictureInPictureMode = false;
        pipOwner = null;
        pipFrame = null;
        if (mediaControlsEvents != null) mediaControlsEvents.close();
        if (backgroundLocationEvents != null) backgroundLocationEvents.close();
        if (events != null) events.close();
        pendingStepPermission = null;
        dismissPresentation(presentation); services.dispose();
        for(ArrayList<Frame> stack:stacks.values()) for(Frame f:stack) f.dispose();
        // Queue cleanup after the last snapshot has dispatched its read.
        pendingReads.clear();
        snapshots.execute(this::finishScreenReads);
        // Go Stop drains in-flight commands. Start/Stop of successive activities
        // are ordered even when Android recreates the Activity.
        snapshots.shutdown(); workers.shutdown(); watches.shutdown();
        eventControl.shutdown(); eventWaits.shutdown(); audioWaits.shutdown(); motionWaits.shutdown(); geofenceWaits.shutdown(); backgroundLocationWaits.shutdown(); mediaControlsWaits.shutdown();
        lifecycle.execute(() -> {
            try {
                snapshots.awaitTermination(15,TimeUnit.SECONDS);
                screenReads.awaitTermination(15,TimeUnit.SECONDS);
                if (eventSource) {
                    eventControl.awaitTermination(15,TimeUnit.SECONDS);
                    try { command(JSON.object("kind", "events-close", "connection", connection)); }
                    catch (Exception e) { Log.w("gofastr-native", "Could not close app event source", e); }
                }
                workers.awaitTermination(15,TimeUnit.SECONDS);
                if (backendAcquired) BackendRuntime.release(backend);
            }
            catch(Exception e) { Log.e("gofastr-native","stop failed",e); }
        });
        super.onDestroy();
    }

    JSONObject command(JSONObject request) throws Exception {
        request.put("version",1);
        JSONObject reply=new JSONObject(backend.command(request.toString()));
        if(reply.optInt("version")!=1) throw new IllegalStateException("Incompatible mobile protocol");
        return reply;
    }
    private static boolean hasOperation(JSONArray operations, String operation) {
        if (operations == null) return false;
        for (int i = 0; i < operations.length(); i++) {
            if (operation.equals(operations.optString(i))) return true;
        }
        return false;
    }
    private void applyPasskeySupport(Map<String,String> capabilities, Map<String,List<String>> operations) {
        // The core passkey service owns this capability after extension discovery.
        boolean passkeys = services.supportsPasskeys();
        capabilities.put(Passkeys.CAPABILITY, passkeys ? "available" : "unavailable");
        if (passkeys) operations.put(Passkeys.CAPABILITY, Passkeys.operations());
        else operations.remove(Passkeys.CAPABILITY);
    }
    private JSONObject connect(Map<String,String> capabilities, Map<String,List<String>> operations) throws Exception {
        JSONObject advertised = new JSONObject(capabilities);
        List<String> bluetoothOperations = operations.get(BluetoothLE.CAPABILITY);
        if (bluetoothOperations != null && bluetoothOperations.contains(BluetoothLE.CONNECT)) {
            advertised.put(BluetoothLE.GATT_CAPABILITY, "available");
        }
        JSONObject hello = JSON.object("minimum", 1, "maximum", 1, "renderer", "android", "capabilities", advertised);
        hello.put("operations", new JSONObject(operations));
        List<String> fileOps = operations.get("files/v1");
        List<String> sharingOps = operations.get("sharing/v1");
        List<String> clipboardOps = operations.get("clipboard/v1");
        List<String> notificationOps = operations.get("notifications/v1");
        List<String> videoOps = operations.get(VideoPlayer.CAPABILITY);
        List<String> motionOps = operations.get(MotionSensors.CAPABILITY);
        List<String> nfcOps = operations.get(NfcReader.CAPABILITY);
        List<String> photoOps = operations.get(PhotoLibrary.CAPABILITY);
        List<String> audioOps = operations.get(AudioObserver.CAPABILITY);
        List<String> locationOps = operations.get("location/v1");
        try {
            boolean downgradedContacts = false;
            for (;;) {
                JSONObject result = command(JSON.object("kind", "hello", "hello", hello));
                JSONObject error = result.optJSONObject("error");
                if (error == null) return result;
                String message = error.optString("message");
                // Older Go runtimes reject unknown capabilities before opening a connection.
                if (notificationOps != null) {
                    boolean invalidNotification = "nativeui: invalid operation for capability \"notifications/v1\"".equals(message)
                            || "nativeui: invalid operations for capability \"notifications/v1\"".equals(message)
                            || "nativeui: invalid operation \"attachment\" for capability \"notifications/v1\"".equals(message);
                    if (invalidNotification && notificationOps.contains("attachment")) {
                        notificationOps = omitCapabilityOperation(hello, "notifications/v1", notificationOps, "attachment");
                        continue;
                    }
                    if (invalidNotification && (notificationOps.contains("inline-reply") || notificationOps.contains("badge-count"))) {
                        notificationOps = omitCapabilityOperation(hello, "notifications/v1", notificationOps, "inline-reply");
                        notificationOps = omitCapabilityOperation(hello, "notifications/v1", notificationOps, "badge-count");
                        continue;
                    }
                }
                if (videoOps != null && videoOps.contains(VideoPlayer.PICTURE_IN_PICTURE)
                        && (("nativeui: invalid operation \"" + VideoPlayer.PICTURE_IN_PICTURE + "\" for capability \"" + VideoPlayer.CAPABILITY + "\"").equals(message)
                            || ("nativeui: invalid operation for capability \"" + VideoPlayer.CAPABILITY + "\"").equals(message)
                            || ("nativeui: invalid operations for capability \"" + VideoPlayer.CAPABILITY + "\"").equals(message))) {
                    videoOps = omitVideoOperation(hello, videoOps, VideoPlayer.PICTURE_IN_PICTURE);
                    continue;
                }
                if (nfcOps != null && nfcOps.contains(NfcReader.WRITE_NDEF)
                        && (("nativeui: invalid operation \"" + NfcReader.WRITE_NDEF + "\" for capability \"" + NfcReader.CAPABILITY + "\"").equals(message)
                            || ("nativeui: invalid operation for capability \"" + NfcReader.CAPABILITY + "\"").equals(message)
                            || ("nativeui: invalid operations for capability \"" + NfcReader.CAPABILITY + "\"").equals(message))) {
                    nfcOps = omitCapabilityOperation(hello, NfcReader.CAPABILITY, nfcOps, NfcReader.WRITE_NDEF);
                    continue;
                }
                if (photoOps != null && photoOps.contains(PhotoLibrary.PICK_MEDIA)
                        && (("nativeui: invalid operation \"" + PhotoLibrary.PICK_MEDIA + "\" for capability \"" + PhotoLibrary.CAPABILITY + "\"").equals(message)
                            || ("nativeui: invalid operation for capability \"" + PhotoLibrary.CAPABILITY + "\"").equals(message)
                            || ("nativeui: invalid operations for capability \"" + PhotoLibrary.CAPABILITY + "\"").equals(message)
                            || "nativeui: media pick requires streamed files".equals(message))) {
                    photoOps = omitCapabilityOperation(hello, PhotoLibrary.CAPABILITY, photoOps, PhotoLibrary.PICK_MEDIA);
                    if (photoOps.isEmpty()) advertised.put(PhotoLibrary.CAPABILITY, "unavailable");
                    continue;
                }
                if (audioOps != null && audioOps.contains(AudioObserver.SELECT_ROUTE)
                        && (("nativeui: invalid operation \"" + AudioObserver.SELECT_ROUTE + "\" for capability \"" + AudioObserver.CAPABILITY + "\"").equals(message)
                            || ("nativeui: invalid operation for capability \"" + AudioObserver.CAPABILITY + "\"").equals(message)
                            || ("nativeui: invalid operations for capability \"" + AudioObserver.CAPABILITY + "\"").equals(message))) {
                    audioOps = omitAudioOperation(hello, audioOps, AudioObserver.SELECT_ROUTE);
                    continue;
                }
                if (locationOps != null && hasAnyBackgroundLocationOperation(locationOps)
                        && (isInvalidBackgroundLocationMessage(message)
                            || "nativeui: invalid operation for capability \"location/v1\"".equals(message)
                            || "nativeui: invalid operations for capability \"location/v1\"".equals(message))) {
                    locationOps = omitBackgroundLocationOperations(hello, locationOps);
                    continue;
                }
                if (fileOps != null) {
                    boolean invalid = "nativeui: invalid operation for capability \"files/v1\"".equals(message)
                            || "nativeui: invalid operations for capability \"files/v1\"".equals(message);
                    if ((invalid || "nativeui: folder import requires streamed files".equals(message))
                            && fileOps.contains("folder-import")) {
                        fileOps = omitFileOperation(hello, fileOps, "folder-import");
                        continue;
                    }
                    if (invalid && fileOps.contains("bookmarks")) {
                        fileOps = omitFileOperation(hello, fileOps, "bookmarks");
                        continue;
                    }
                    if ((invalid || "nativeui: multi-file import requires streamed files".equals(message))
                            && fileOps.contains("multi-import")) {
                        fileOps = omitFileOperation(hello, fileOps, "multi-import");
                        continue;
                    }
                }
                if (sharingOps != null && sharingOps.contains("stream-files")
                        && ("nativeui: invalid operation \"stream-files\" for capability \"sharing/v1\"".equals(message)
                            || "nativeui: invalid operation for capability \"sharing/v1\"".equals(message)
                            || "nativeui: invalid operations for capability \"sharing/v1\"".equals(message))) {
                    sharingOps = omitCapabilityOperation(hello, "sharing/v1", sharingOps, "stream-files");
                    continue;
                }
                if (clipboardOps != null
                        && ("nativeui: invalid operation for capability \"clipboard/v1\"".equals(message)
                            || "nativeui: invalid operations for capability \"clipboard/v1\"".equals(message))) {
                    if (clipboardOps.contains("read-files") || clipboardOps.contains("write-files")) {
                        clipboardOps = omitClipboardOperations(hello, clipboardOps, "read-files", "write-files");
                        continue;
                    }
                    if (clipboardOps.contains("read-image") || clipboardOps.contains("write-image")) {
                        clipboardOps = omitClipboardOperations(hello, clipboardOps, "read-image", "write-image");
                        continue;
                    }
                    if (hello.getJSONObject("operations").has("clipboard/v1")) {
                        hello.getJSONObject("operations").remove("clipboard/v1");
                        clipboardOps = Collections.emptyList();
                        continue;
                    }
                }
                if (motionOps != null && motionOps.contains(MotionSensors.STEPS)
                        && (("nativeui: invalid operation \"" + MotionSensors.STEPS + "\" for capability \"" + MotionSensors.CAPABILITY + "\"").equals(message)
                            || ("nativeui: invalid operation for capability \"" + MotionSensors.CAPABILITY + "\"").equals(message)
                            || ("nativeui: invalid operations for capability \"" + MotionSensors.CAPABILITY + "\"").equals(message))) {
                    motionOps = omitMotionOperation(hello, motionOps, MotionSensors.STEPS);
                    continue;
                }
                if ("nativeui: invalid capability \"motion/v1\"".equals(message) && advertised.has(MotionSensors.CAPABILITY)) {
                    omitMotion(hello);
                    continue;
                }
                if (omitUnknownCapability(hello, WindowBrightness.CAPABILITY, message)) continue;
                if (omitUnknownCapability(hello, ScreenOrientation.CAPABILITY, message)) continue;
                if (omitUnknownCapability(hello, StatusBar.CAPABILITY, message)) continue;
                if (omitUnknownCapability(hello, NfcReader.CAPABILITY, message)) {
                    nfcOps = null;
                    continue;
                }
                if (omitUnknownCapability(hello, "notification-actions/v1", message)) continue;
                if (omitUnknownCapability(hello, Passkeys.CAPABILITY, message)) continue;
                if (omitUnknownCapability(hello, StoreReview.CAPABILITY, message)) continue;
                if (omitUnknownCapability(hello, SystemHandoff.CAPABILITY, message)) continue;
                if (omitUnknownCapability(hello, "app-settings/v1", message)) continue;
                if (omitUnknownCapability(hello, "widget-actions/v1", message)) continue;
                if (omitUnknownCapability(hello, "quick-actions/v1", message)) continue;
                if (omitUnknownCapability(hello, BluetoothLE.CAPABILITY, message)) {
                    advertised.remove(BluetoothLE.GATT_CAPABILITY);
                    continue;
                }
                // A scan-only runtime echoes operation names it cannot handle.
                if (omitUnknownCapability(hello, BluetoothLE.GATT_CAPABILITY, message)) {
                    hello.getJSONObject("operations").put(BluetoothLE.CAPABILITY,
                            new JSONArray(Collections.singletonList(BluetoothLE.SCAN)));
                    continue;
                }
                if (omitUnknownCapability(hello, "media-controls/v1", message)) continue;
                if (("nativeui: invalid operation for capability \"contacts/v1\"".equals(message)
                        || "nativeui: invalid operations for capability \"contacts/v1\"".equals(message))
                        && hello.getJSONObject("operations").has("contacts/v1")) {
                    List<String> original = operations.get("contacts/v1");
                    List<String> legacy = legacyContactOperations(original);
                    if (!downgradedContacts && !legacy.isEmpty() && original != null && legacy.size() < original.size()) {
                        downgradedContacts = true;
                        hello.getJSONObject("operations").put("contacts/v1", new JSONArray(legacy));
                    } else {
                        hello.getJSONObject("operations").remove("contacts/v1");
                    }
                    continue;
                }
                if (omitUnknownCapability(hello, "table/v1", message)) continue;
                if (omitUnknownCapability(hello, Grids.CAPABILITY, message)) continue;
                if (omitUnknownCapability(hello, VideoPlayer.CAPABILITY, message)) continue;
                if (omitUnknownCapability(hello, RichText.CAPABILITY, message)) continue;
                if (omitUnknownCapability(hello, "view/v1", message)) continue;
                if (omitUnknownCapability(hello, "viewport/v1", message)) continue;
                if (omitUnknownCapability(hello, "number-field/v1", message)) continue;
                if (omitUnknownCapability(hello, "secure-text-field/v1", message)) continue;
                if (omitUnknownCapability(hello, "slider/v1", message)) continue;
                if (omitUnknownCapability(hello, "progress/v1", message)) continue;
                if (omitUnknownCapability(hello, "sectioned-list/v1", message)) continue;
                if (omitUnknownCapability(hello, "list-reorder/v1", message)) continue;
                if (omitUnknownCapability(hello, "pdf-preview/v1", message)) continue;
                if (omitUnknownCapability(hello, "print/v1", message)) continue;
                if ("nativeui: invalid capability \"background-jobs/v1\"".equals(message) && advertised.has("background-jobs/v1")) {
                    advertised.remove("background-jobs/v1");
                } else if ("nativeui: invalid capability \"lifecycle/v1\"".equals(message) && advertised.has("lifecycle/v1")) {
                    omitMotion(hello);
                    omitWindowBrightness(hello);
                    omitScreenOrientation(hello);
                    omitStatusBar(hello);
                    omitNfc(hello);
                    nfcOps = null;
                    advertised.remove("notification-actions/v1");
                    omitPasskeys(hello);
                    omitStoreReview(hello);
                    advertised.remove("widget-actions/v1");
                    advertised.remove("quick-actions/v1");
                    advertised.remove("media-controls/v1");
                    hello.getJSONObject("operations").remove("media-controls/v1");
                    advertised.remove("table/v1");
                    advertised.remove(Grids.CAPABILITY);
                    omitVideo(hello);
                    advertised.remove(RichText.CAPABILITY);
                    advertised.remove("view/v1");
                    advertised.remove("number-field/v1");
                    advertised.remove("secure-text-field/v1");
                    advertised.remove("slider/v1");
                    advertised.remove("progress/v1");
                    advertised.remove("sectioned-list/v1");
                    advertised.remove("list-reorder/v1");
                    advertised.remove("pdf-preview/v1");
                    advertised.remove("print/v1");
                    hello.getJSONObject("operations").remove("print/v1");
                    advertised.remove("lifecycle/v1");
                    downgradeAudio(hello, operations);
                    audioOps = null;
                    if (operations.containsKey("network/v1") && operations.get("network/v1").contains("status")) {
                        hello.getJSONObject("operations").put("network/v1", new JSONArray(Collections.singletonList("status")));
                    } else {
                        advertised.remove("network/v1");
                        hello.getJSONObject("operations").remove("network/v1");
                    }
                    if (operations.containsKey("location/v1")) {
                        locationOps = Arrays.asList("status", "authorize", "current", "track");
                        hello.getJSONObject("operations").put("location/v1", new JSONArray(locationOps));
                    }
                    if (operations.containsKey("clipboard/v1")) hello.getJSONObject("operations").put("clipboard/v1", new JSONArray(Arrays.asList("read", "write")));
                    if (clipboardOps != null) clipboardOps = Arrays.asList("read", "write");
                    fileOps = omitFileOperation(hello, fileOps, "bookmarks");
                    fileOps = omitFileOperation(hello, fileOps, "multi-import");
                    fileOps = omitFileOperation(hello, fileOps, "folder-import");
                    sharingOps = omitCapabilityOperation(hello, "sharing/v1", sharingOps, "stream-files");
                    notificationOps = omitCapabilityOperation(hello, "notifications/v1", notificationOps, "attachment");
                    notificationOps = omitCapabilityOperation(hello, "notifications/v1", notificationOps, "inline-reply");
                    notificationOps = omitCapabilityOperation(hello, "notifications/v1", notificationOps, "badge-count");
                    if (photoOps != null && photoOps.contains(PhotoLibrary.PICK_MEDIA)) {
                        photoOps = omitCapabilityOperation(hello, PhotoLibrary.CAPABILITY, photoOps, PhotoLibrary.PICK_MEDIA);
                        if (photoOps.isEmpty()) advertised.put(PhotoLibrary.CAPABILITY, "unavailable");
                    }
                    hello.getJSONObject("operations").put("deviceinfo/v1", new JSONArray(Arrays.asList("info", "battery")));
                } else return result;
            }
        } catch (Exception e) {
            // Older Go runtimes reject the extra field before opening a connection.
            if (!"nativeui: invalid command".equals(e.getMessage())) throw e;
            advertised.remove("lifecycle/v1");
            advertised.remove(Grids.CAPABILITY);
            advertised.remove(SystemHandoff.CAPABILITY);
            advertised.remove("app-settings/v1");
            advertised.remove("widget-actions/v1");
            advertised.remove("quick-actions/v1");
            advertised.remove(BluetoothLE.CAPABILITY);
            advertised.remove(BluetoothLE.GATT_CAPABILITY);
            advertised.remove("media-controls/v1");
            advertised.remove("background-jobs/v1");
            advertised.remove("notification-actions/v1");
            downgradeAudio(hello, operations);
            advertised.remove("sectioned-list/v1");
            advertised.remove("list-reorder/v1");
            advertised.remove("pdf-preview/v1");
            advertised.remove("print/v1");
            advertised.remove("table/v1");
            advertised.remove(VideoPlayer.CAPABILITY);
            advertised.remove(RichText.CAPABILITY);
            advertised.remove("view/v1");
            advertised.remove("view-patch/v1");
            advertised.remove("number-field/v1");
            advertised.remove("secure-text-field/v1");
            advertised.remove("slider/v1");
            advertised.remove("progress/v1");
            omitMotion(hello);
            omitWindowBrightness(hello);
            omitScreenOrientation(hello);
            omitStatusBar(hello);
            omitNfc(hello);
            omitPasskeys(hello);
            omitVideo(hello);
            omitStoreReview(hello);
            List<String> initialPhotoOps = operations.get(PhotoLibrary.CAPABILITY);
            if (initialPhotoOps != null && !initialPhotoOps.contains(PhotoLibrary.LIBRARY)) {
                advertised.put(PhotoLibrary.CAPABILITY, "unavailable");
            }
            advertised.remove("viewport/v1");
            hello.remove("operations");
            return command(JSON.object("kind", "hello", "hello", hello));
        }
    }
    private static void downgradeAudio(JSONObject hello, Map<String,List<String>> operations) throws Exception {
        List<String> audioOps = operations.get("audio/v1");
        if (audioOps == null) return;
        hello.getJSONObject("operations").remove("audio/v1");
        if (!audioOps.contains("record")) {
            hello.getJSONObject("capabilities").put("audio/v1", "unavailable");
        }
    }
    private static List<String> omitAudioOperation(JSONObject hello, List<String> audioOps, String operation) throws Exception {
        List<String> kept = omitCapabilityOperation(hello, AudioObserver.CAPABILITY, audioOps, operation);
        if (kept != null && kept.isEmpty()) {
            hello.getJSONObject("capabilities").put(AudioObserver.CAPABILITY, "unavailable");
        }
        return kept;
    }
    private static boolean omitUnknownCapability(JSONObject hello, String capability, String message) throws Exception {
        if (!message.equals("nativeui: invalid capability \"" + capability + "\"")) return false;
        hello.getJSONObject("operations").remove(capability);
        return hello.getJSONObject("capabilities").remove(capability) != null;
    }
    private static List<String> omitFileOperation(JSONObject hello, List<String> fileOps, String operation) throws Exception {
        return omitCapabilityOperation(hello, "files/v1", fileOps, operation);
    }
    private static List<String> omitCapabilityOperation(JSONObject hello, String capability, List<String> currentOps, String operation) throws Exception {
        if (currentOps == null || !currentOps.contains(operation)) return currentOps;
        List<String> kept = new ArrayList<>(currentOps);
        kept.remove(operation);
        if (kept.isEmpty()) hello.getJSONObject("operations").remove(capability);
        else hello.getJSONObject("operations").put(capability, new JSONArray(kept));
        return kept;
    }
    private static List<String> omitVideoOperation(JSONObject hello, List<String> videoOps, String operation) throws Exception {
        if (videoOps == null || !videoOps.contains(operation)) return videoOps;
        List<String> kept = new ArrayList<>(videoOps);
        kept.remove(operation);
        if (kept.isEmpty()) hello.getJSONObject("operations").remove(VideoPlayer.CAPABILITY);
        else hello.getJSONObject("operations").put(VideoPlayer.CAPABILITY, new JSONArray(kept));
        return kept;
    }
    private static List<String> omitClipboardOperations(JSONObject hello, List<String> clipboardOps, String... omitted) throws Exception {
        if (clipboardOps == null) return null;
        List<String> kept = new ArrayList<>(clipboardOps);
        for (String op : omitted) kept.remove(op);
        if (kept.isEmpty()) hello.getJSONObject("operations").remove("clipboard/v1");
        else hello.getJSONObject("operations").put("clipboard/v1", new JSONArray(kept));
        return kept;
    }
    private static List<String> omitMotionOperation(JSONObject hello, List<String> motionOps, String operation) throws Exception {
        List<String> kept = omitCapabilityOperation(hello, MotionSensors.CAPABILITY, motionOps, operation);
        if (kept != null && kept.isEmpty()) {
            hello.getJSONObject("capabilities").remove(MotionSensors.CAPABILITY);
        }
        return kept;
    }
    private static boolean hasAnyBackgroundLocationOperation(List<String> locationOps) {
        return locationOps.contains(BackgroundLocation.AUTHORIZE)
                || locationOps.contains(BackgroundLocation.START)
                || locationOps.contains(BackgroundLocation.STOP)
                || locationOps.contains(BackgroundLocation.OBSERVE);
    }
    private static boolean isInvalidBackgroundLocationMessage(String message) {
        return ("nativeui: invalid operation \"" + BackgroundLocation.AUTHORIZE + "\" for capability \"location/v1\"").equals(message)
                || ("nativeui: invalid operation \"" + BackgroundLocation.START + "\" for capability \"location/v1\"").equals(message)
                || ("nativeui: invalid operation \"" + BackgroundLocation.STOP + "\" for capability \"location/v1\"").equals(message)
                || ("nativeui: invalid operation \"" + BackgroundLocation.OBSERVE + "\" for capability \"location/v1\"").equals(message);
    }
    private static List<String> omitBackgroundLocationOperations(JSONObject hello, List<String> locationOps) throws Exception {
        List<String> kept = new ArrayList<>(locationOps);
        kept.remove(BackgroundLocation.AUTHORIZE);
        kept.remove(BackgroundLocation.START);
        kept.remove(BackgroundLocation.STOP);
        kept.remove(BackgroundLocation.OBSERVE);
        if (kept.isEmpty()) hello.getJSONObject("operations").remove("location/v1");
        else hello.getJSONObject("operations").put("location/v1", new JSONArray(kept));
        return kept;
    }
    private static void omitMotion(JSONObject hello) throws Exception {
        hello.getJSONObject("capabilities").remove(MotionSensors.CAPABILITY);
        hello.getJSONObject("operations").remove(MotionSensors.CAPABILITY);
    }
    private static void omitStatusBar(JSONObject hello) throws Exception {
        hello.getJSONObject("capabilities").remove(StatusBar.CAPABILITY);
        hello.getJSONObject("operations").remove(StatusBar.CAPABILITY);
    }
    private static void omitVideo(JSONObject hello) throws Exception {
        hello.getJSONObject("capabilities").remove(VideoPlayer.CAPABILITY);
        hello.getJSONObject("operations").remove(VideoPlayer.CAPABILITY);
    }
    private static void omitStoreReview(JSONObject hello) throws Exception {
        hello.getJSONObject("capabilities").remove(StoreReview.CAPABILITY);
        hello.getJSONObject("operations").remove(StoreReview.CAPABILITY);
    }
    private static void omitScreenOrientation(JSONObject hello) throws Exception {
        hello.getJSONObject("capabilities").remove(ScreenOrientation.CAPABILITY);
        hello.getJSONObject("operations").remove(ScreenOrientation.CAPABILITY);
    }
    private static void omitWindowBrightness(JSONObject hello) throws Exception {
        hello.getJSONObject("capabilities").remove(WindowBrightness.CAPABILITY);
        hello.getJSONObject("operations").remove(WindowBrightness.CAPABILITY);
    }
    private static void omitNfc(JSONObject hello) throws Exception {
        hello.getJSONObject("capabilities").remove(NfcReader.CAPABILITY);
        hello.getJSONObject("operations").remove(NfcReader.CAPABILITY);
    }
    private static void omitPasskeys(JSONObject hello) throws Exception {
        hello.getJSONObject("capabilities").remove(Passkeys.CAPABILITY);
        hello.getJSONObject("operations").remove(Passkeys.CAPABILITY);
    }
    private static List<String> legacyContactOperations(List<String> advertised) {
        if (advertised == null) return Collections.emptyList();
        List<String> legacy = new ArrayList<>();
        for (String op : advertised) {
            if ("single-phone".equals(op) || "single-email".equals(op) || "single-postal".equals(op) || "session".equals(op)) {
                legacy.add(op);
            }
        }
        return legacy;
    }
    private JSONObject request(Frame f,String kind) {
        return JSON.object("kind",kind,"connection",connection,"instance",f.instance,"revision",f.revision,"values",new JSONObject(f.values));
    }
    private void shortCall(JSONObject request, Consumer<JSONObject> done) {
        boolean opening = "open".equals(request.optString("kind"));
        Runnable call = () -> {
            JSONObject reply;
            try { reply=command(request); }
            catch(Exception e) { Log.e("gofastr-native","command failed",e); reply=JSON.object("error",JSON.object("code","transport","message","The app could not confirm this operation. It was not retried.")); }
            final JSONObject result=reply;
            String destination = opening ? result.optString("instance") : "";
            boolean issued = !destination.isEmpty() && !destination.equals(request.optString("instance"))
                    && !destination.equals(request.optString("retaining"));
            if (issued) unmounted.add(destination);
            main.post(() -> {
                if (destroyed) return;
                if (issued) unmounted.remove(destination);
                try { done.accept(result); }
                finally {
                    if (opening) {
                        pendingReads.removeFirst();
                        dispatchNextRead();
                    }
                }
            });
        };
        if (!opening) { snapshots.execute(call); return; }
        pendingReads.addLast(call);
        if (pendingReads.size() == 1) dispatchNextRead();
    }
    private void dispatchNextRead() {
        // Wait for the previous callback to queue any close of an unused
        // same-draft replacement. Later checkpoints need not wait for a read.
        Runnable next = pendingReads.peekFirst();
        if (next != null) snapshots.execute(() -> screenReads.execute(next));
    }
    private void finishScreenReads() {
        // A completed read may still be waiting for its main-thread callback.
        screenReads.execute(() -> {
            for (String instance : unmounted) {
                try { command(closeRequest(instance)); }
                catch (Exception e) { Log.w("gofastr-native", "Could not close an unused screen", e); }
            }
            unmounted.clear();
        });
        screenReads.shutdown();
    }
    // One foreground task per frame. Continuations get new request IDs, but
    // the action, foreground authority and edits belong to the original submission.
    private static final class Submission {
        String instance;
        final String action, composerEdit, rowId;
        final byte[] parameters, rowDigest;
        long revision;
        final long secureRevision, composerRevision;
        final boolean committing;
        long generation, returnedGeneration = -1;
        int returnCode = -1;
        String authentication = "", taskId = "";
        boolean permissionReturn;
        boolean saved;

        Submission(Frame frame, String action, Map<String,String> extra, long generation) {
            instance = frame.instance;
            this.action = action;
            composerEdit = extra == null ? null : extra.get("_gfw_composer_edit");
            rowId = extra == null ? null : extra.get("row");
            parameters = parameters(extra);
            rowDigest = rowDigest(frame.screen, rowId);
            this.generation = generation;
            committing = (extra != null && extra.containsKey("row")) || commits(frame.screen, action);
            revision = frame.revision;
            secureRevision = frame.secureRevision;
            composerRevision = frame.composerRevision;
        }

        boolean edited(Frame frame) {
            return inputChanged(frame) || composerRevision != frame.composerRevision;
        }

        // A row or view can share its action ID with other targets. Compare
        // parameters without retaining text from secure view controls. Composer
        // sends use the edit ID and typing revision, even after clearing the field.
        static byte[] parameters(Map<String,String> extra) {
            if (extra == null || extra.isEmpty() || extra.containsKey("_gfw_composer_edit")) return null;
            return sha256(new JSONObject(new TreeMap<>(extra)).toString());
        }

        static byte[] rowDigest(JSONObject screen, String rowId) {
            if (screen == null || rowId == null || rowId.isEmpty()) return null;
            JSONObject list = screen.optJSONObject("list");
            if (list == null) return null;
            JSONObject match = findRow(JSON.array(list, "rows"), rowId);
            if (match == null) {
                JSONArray sections = JSON.array(list, "sections");
                for (int i = 0; i < sections.length() && match == null; i++) {
                    JSONObject section = sections.optJSONObject(i);
                    if (section != null) match = findRow(JSON.array(section, "rows"), rowId);
                }
            }
            return match == null ? null : sha256(match.toString());
        }

        private static JSONObject findRow(JSONArray rows, String rowId) {
            for (int i = 0; i < rows.length(); i++) {
                JSONObject row = rows.optJSONObject(i);
                if (row != null && rowId.equals(row.optString("id"))) return row;
            }
            return null;
        }

        private static byte[] sha256(String text) {
            try {
                return java.security.MessageDigest.getInstance("SHA-256").digest(text.getBytes(java.nio.charset.StandardCharsets.UTF_8));
            } catch (java.security.NoSuchAlgorithmException unavailable) {
                throw new IllegalStateException("SHA-256 unavailable", unavailable);
            }
        }

        boolean inputChanged(Frame frame) {
            return inputChanged(frame, frame.revision);
        }

        boolean inputChanged(Frame frame, long frameRevision) {
            return revision != frameRevision || secureRevision != frame.secureRevision
                    || (composerEdit != null && composerRevision != frame.composerRevision);
        }

        boolean matchesRecoveredRow(JSONObject screen) {
            if (rowId == null || rowId.isEmpty()) return true;
            return Arrays.equals(rowDigest, rowDigest(screen, rowId));
        }

        void rebind(String nextInstance, long nextRevision) {
            instance = nextInstance;
            revision = nextRevision;
        }

        void guardRetry(Frame frame) {
            if (saved && !action.isEmpty() && instance.equals(frame.instance) && !inputChanged(frame)) frame.savedActions.add(this);
        }

        void beginResult(JSONObject extras, long currentGeneration) {
            returnCode = -1;
            JSONObject result = extras.optJSONObject("serviceResult");
            if (result == null) result = extras.optJSONObject("fileResult");
            String id = extras.optString("serviceId", extras.optString("fileId"));
            if (result == null || taskId.isEmpty() || !taskId.equals(id) || !"completed".equals(result.optString("status"))) {
                returnedGeneration = -1;
            } else if (!authentication.isEmpty()) {
                // The credential manager and sign-in callback deliver typed
                // results directly. Closing a browser alone is insufficient.
                returnedGeneration = result.optJSONObject(authentication) != null ? currentGeneration : -1;
            }
        }

        void completed(JSONObject response, JSONObject reply, long currentGeneration) {
            // Only a successful complete confirms the result. Another pause
            // during the write or complete invalidates even a system return.
            if (returnedGeneration == currentGeneration) generation = currentGeneration;
            returnedGeneration = -1;
            saved |= reply.optBoolean("committed", committing) || response.optJSONObject("saved") != null;
            JSONObject service = response.optJSONObject("service");
            authentication = "";
            if (service != null && generation == currentGeneration) {
                if (service.has("authentication")) authentication = "authentication";
                else if (service.has("passkey")) authentication = "passkey";
            }
            taskId = reply.optString("serviceId", reply.optString("fileId"));
        }
    }
    // Only a matching result from a prompt that this live task launched
    // can bridge a pause. A Go continuation alone never renews authority.
    private Submission systemTask() {
        if (destroyed || isFinishing() || current == null || current.retired || current.busy
                || services == null || !services.busy()) return null;
        Submission task = current.continuation;
        return task != null && !task.taskId.isEmpty() && task.instance.equals(current.instance) ? task : null;
    }
    private void expectSystemResult(int code, boolean permission) {
        Submission task = systemTask();
        if (task == null || code < 0 || (task.generation != foregroundGeneration && task.returnedGeneration != foregroundGeneration)) return;
        task.returnedGeneration = -1;
        task.returnCode = code;
        task.permissionReturn = permission;
    }
    private void receivedSystemResult(int code, boolean permission) {
        Submission task = systemTask();
        if (task == null || code < 0 || task.returnCode != code || task.permissionReturn != permission) return;
        task.returnCode = -1;
        task.returnedGeneration = foregroundGeneration;
    }
    // The editor stays live while Go loads an action's destination. Keep the
    // identity of the action separate from the instance returned by open.
    private final class ActionOpen {
        final Frame source;
        final String instance, requestId, effectId;
        final Submission submission;
        final boolean replace;
        boolean settled;

        ActionOpen(Frame frame, JSONObject sent, JSONObject reply, boolean replacing, Submission submission) {
            source = frame;
            instance = sent.optString("instance");
            requestId = sent.optString("requestId");
            effectId = JSON.values(reply.optJSONObject("effectIds")).get("navigation");
            this.submission = submission;
            replace = replacing;
        }

        boolean ownsSource() {
            return !source.retired && instance.equals(source.instance) && instance.equals(submission.instance);
        }

        boolean eligible() {
            return !settled && !destroyed && source == current && ownsSource() && !source.uncertain && !isFinishing()
                    && submission.generation == foregroundGeneration && !superseded();
        }
        // A confirmed edit can restore a separate draft without a keystroke.
        // Only replace destroys the source and its remaining local input.
        boolean wouldLoseInput() {
            return replace && (source.hasComposerDraft() || !source.secureValues.isEmpty() || source.hasViewUnsentInput());
        }
        boolean superseded() {
            return wouldLoseInput() || ((replace || submission.saved) && submission.edited(source));
        }
        boolean active() { return foreground && eligible(); }

        void settle(String status) {
            if (settled) return;
            settled = true;
            if (source.actionOpen == this) source.actionOpen = null;
            ack(instance, requestId, effectId, "navigation/v1", status);
            if (destroyed || !ownsSource() || "completed".equals(status)) return;
            boolean edited = submission.edited(source);
            submission.guardRetry(source);
            if (source != current) return;
            if (edited) {
                source.status(submission.saved ? "Saved. Your newer edits are still here." : "Your latest edits are still here.");
                checkpoint(source, null);
            } else if (wouldLoseInput()) {
                source.status(submission.saved ? "Saved. Your unsent text is still here." : "Your unsent text is still here.");
            } else if (submission.saved) {
                source.status("failed".equals(status)
                        ? "Saved. The next screen could not open. Go back to see your changes."
                        : "Saved. Go back to see your changes.");
            }
            toolbar();
        }
    }

    private static boolean commits(JSONObject screen, String id) {
        JSONArray actions = JSON.array(screen, "actions");
        for (int i = 0; i < actions.length(); i++) {
            JSONObject action = actions.optJSONObject(i);
            if (id.equals(action.optString("id"))) return action.optBoolean("commit");
        }
        JSONObject composer = screen.optJSONObject("composer");
        return composer != null && !id.isEmpty() && id.equals(composer.optString("action"));
    }

    private void open(String route,Map<String,String> values,String kind,Frame reuse) { open(route,values,kind,reuse,""); }
    private void open(String route,Map<String,String> values,String kind,Frame reuse,String target) {
        open(route, values, kind, reuse, target, null);
    }
    private void open(String route,Map<String,String> values,String kind,Frame reuse,String target,ActionOpen action) {
        boolean automaticRecovery = reuse != null && reuse.recoveringSavedActions;
        if (reuse != null) reuse.recoveringSavedActions = false;
        if(destroyed) return;
        if (action != null && !action.active()) { action.settle("cancelled"); return; }
        int id=opens.begin(reuse!=null);
        if(id==0) { if (action != null) action.settle("cancelled"); return; }
        clipboardGeneration++;
        navigationPending=true; stopWatch();
        if(current!=null) current.listRenderer.setInteractive(false);
        if (action != null) action.source.updateComposerSendState();
        int generation=privacyGeneration;
        JSONObject request=JSON.object("kind","open","connection",connection,"route",route,"revision",0,"values",new JSONObject(values));
        if (action != null && action.replace) put(request, "instance", action.instance);
        else if (action != null && retainingOpen) put(request, "retaining", action.instance);
        ScreenViewport openViewport = screenViewport;
        if (viewportEnabled && openViewport != null) { put(request, "viewport", openViewport.wire()); reportedViewport = openViewport; }
        shortCall(request, reply -> {
            String destination = reply.optString("instance");
            boolean issued = !destination.isEmpty() && (action == null || !action.instance.equals(destination));
            if(generation!=privacyGeneration || !opens.end(id)){
                if (issued) retire(destination);
                if (action != null) action.settle("cancelled");
                return;
            }
            navigationPending=false;
            if(current!=null) current.listRenderer.setInteractive(canAct(current));
            if (action != null && !action.active()) {
                if (issued) retire(destination);
                action.settle("cancelled");
                if (current != null) watch(current);
                return;
            }
            if(current==null && kind.equals("root") && reply.has("error") && !route.equals(backend.root())) {
                open(backend.root(), new LinkedHashMap<>(), "root", null);
                return;
            }
            if (action != null && (reply.has("error") || !issued || reply.optJSONObject("screen") == null)) {
                if (issued) retire(destination);
                if (!action.submission.saved && !error(reply, current)) failure("The screen could not open.", null);
                action.settle("failed");
                watch(current);
                return;
            }
            if(error(reply, current)) { if(current!=null) watch(current); return; }
            if (reuse != null && !reuse.canRefreshComposer(reply.optJSONObject("screen"))) {
                if (issued && !destination.equals(reuse.instance)) retire(destination);
                toolbar();
                return;
            }
            Frame replaced = null;
            Frame f=reuse==null?new Frame():reuse;
            try {
                String previous=f.instance;
                JSONObject prevScreen = f.screen;
                long prevRevision = f.revision;
                Map<String,String> prevQuery = prevScreen == null ? Collections.emptyMap() : JSON.values(prevScreen.optJSONObject("values"));
                f.instance=reply.getString("instance"); f.revision=reply.optLong("revision",0);
                f.viewRevision=reply.optLong("viewRevision",0);
                f.screen=reply.getJSONObject("screen"); f.values=JSON.values(f.screen.optJSONObject("values"));
                f.editor=reply.optJSONObject("editor");
                if(f.editor!=null) f.values.putAll(JSON.values(f.editor.optJSONObject("values")));
                f.dataVersion=reply.optString("dataVersion");
                if(!previous.isEmpty()) {
                    boolean sameLiveScreen = automaticRecovery && prevScreen != null && !f.screen.has("form")
                            && prevScreen.optString("route").equals(f.screen.optString("route"))
                            && prevScreen.has("protection") == f.screen.has("protection")
                            && sameComposerDraft(prevScreen, f.screen)
                            && prevQuery.equals(f.values);
                    if (sameLiveScreen && !f.savedActions.isEmpty()) {
                        f.savedActions.removeIf(saved -> saved.inputChanged(f, prevRevision) || !saved.matchesRecoveredRow(f.screen));
                        for (Submission saved : f.savedActions) saved.rebind(f.instance, f.revision);
                    } else {
                        f.savedActions.clear();
                    }
                    f.continuation = null;
                    retire(previous);
                }
                if(reuse==null) {
                    f.modal=kind.equals("sheet");
                    f.build();
                    // Component factories can call back into the host before mount.
                    if (action != null && !action.active()) {
                        close(f);
                        action.settle("cancelled");
                        if (current != null) watch(current);
                        return;
                    }
                    String tab=f.screen.optString("activeTab", activeTab);
                    if(tab.isEmpty()) tab="root";
                    if(stacks.isEmpty() || kind.equals("root")) activeTab=tab;
                    else if(!target.isEmpty()) activeTab=target;
                    ArrayList<Frame> stack=stacks.computeIfAbsent(activeTab,k->new ArrayList<>());
                    if(kind.equals("replace") && !stack.isEmpty()) replaced=stack.remove(stack.size()-1);
                    if(kind.equals("root")) { for(Frame old:stack) close(old); stack.clear(); }
                    stack.add(f);
                } else f.update();
                show(f);
            } catch(Exception e) {
                if (action != null) {
                    if (stack().remove(f)) {
                        if (replaced != null) stack().add(replaced);
                        show(action.source);
                    }
                    close(f);
                    action.settle("failed");
                    if (action.submission.saved) return;
                }
                failure("The screen could not open.",e);
                return;
            }
            if (action != null) action.settle("completed");
            if (replaced != null) close(replaced);
            if(kind.equals("root") && !pendingRoute.isEmpty()) {
                String queued = pendingRoute;
                pendingRoute = "";
                navigate(queued);
            }
        });
    }
    private void cancelOpen() {
        opens.cancel();
        navigationPending=false;
        if (current != null && current.actionOpen != null) current.actionOpen.settle("cancelled");
    }
    private void cancelAskedOpen() {
        if(opens.cancelAsked()) { navigationPending=false;
            if (current != null && current.actionOpen != null) current.actionOpen.settle("cancelled");
            if(current!=null) { current.listRenderer.setInteractive(canAct(current)); watch(current); }
        }
    }
    private void cancelRefresh() { opens.cancelRefresh(); navigationPending=opens.pending(); }
    private JSONObject closeRequest(String instance) {
        return JSON.object("kind","close","connection",connection,"instance",instance,"revision",0);
    }
    private void retire(String instance) {
        shortCall(closeRequest(instance), r -> {});
    }
    private void close(Frame frame) { frame.dispose(); if(!frame.instance.isEmpty()) retire(frame.instance); }
    private void syncDisplayRoot(Frame frame) {
        if (frame == null) return;
        View rootView = frame.displayRoot();
        if (frame.modal) {
            if (frame.modalViewport != null && (frame.modalViewport.getChildCount() != 1 || frame.modalViewport.getChildAt(0) != rootView)) {
                frame.modalViewport.removeAllViews();
                if (rootView.getParent() != null) ((ViewGroup) rootView.getParent()).removeView(rootView);
                frame.modalViewport.addView(rootView, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
            }
            applyModalScreenTheme(frame);
            return;
        }
        if (viewport != null && (viewport.getChildCount() != 1 || viewport.getChildAt(0) != rootView)) {
            viewport.removeAllViews();
            if (rootView.getParent() != null) ((ViewGroup) rootView.getParent()).removeView(rootView);
            viewport.addView(rootView, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        }
        applyScreenTheme(frame);
    }
    private void show(Frame frame) {
        if(frame.retired)return;
        if(current!=null && current!=frame) cancelRefresh();
        if(current!=frame)clipboardGeneration++;
        if(current != frame) endForegroundScreen();
        if(current != frame) departPermissionScreen();
        if (current != frame) releaseOrientation();
        if(frame.screen.has("protection"))getWindow().addFlags(android.view.WindowManager.LayoutParams.FLAG_SECURE);
        else getWindow().clearFlags(android.view.WindowManager.LayoutParams.FLAG_SECURE);
        stopWatch();
        if(current!=null && current!=frame) {
            if (pipOwner != null && current.video == pipOwner) {
                clearVideoPictureInPictureOwner(pipOwner);
            } else if (current.pipIsolated) {
                current.exitPictureInPictureLayout(current.video);
            }
            services.brightness.invalidate();
            services.ownerLost(current);current.scrollY=current.scroll.getScrollY();current.rememberFocus();current.suspend(false);
            View tokenHost=current.displayRoot()!=null?current.displayRoot():current.scroll;
            ((android.view.inputmethod.InputMethodManager)getSystemService(INPUT_METHOD_SERVICE)).hideSoftInputFromWindow(tokenHost.getWindowToken(),0);
        }
        // An in-place refresh keeps the live scroll position and control focus.
        boolean changingFrame=current!=frame;
        current=frame;
        Runnable restoreViewState=frame::restoreShownState;
        for(ArrayList<Frame> stack:stacks.values())for(Frame retained:stack)if(retained!=frame && retained.routeDialog!=null)retained.routeDialog.hide();
        if(frame.modal){
            if(frame.routeDialog==null){
                Dialog dialog=new Dialog(this){
                    @Override public void onBackPressed(){GofastrActivity.this.back();}
                    @Override public void onWindowFocusChanged(boolean focused) {
                        if (!focused && current == frame) clipboardGeneration++;
                        super.onWindowFocusChanged(focused);
                    }
                };
                dialog.requestWindowFeature(android.view.Window.FEATURE_NO_TITLE);dialog.setCancelable(false);dialog.setCanceledOnTouchOutside(false);
                LinearLayout body=column();body.setBackgroundColor(background());frame.modalBody=body;frame.modalBar=row();body.addView(frame.modalBar);
                frame.modalViewport=new FrameLayout(this);
                body.addView(frame.modalViewport,new LinearLayout.LayoutParams(-1,0,1));dialog.setContentView(body);frame.routeDialog=dialog;
                if(android.os.Build.VERSION.SDK_INT>=33)dialog.getOnBackInvokedDispatcher().registerOnBackInvokedCallback(android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT,()->back());
            }
            syncDisplayRoot(frame);
            Window window=frame.routeDialog.getWindow();
            keepAwake.show(frame,window);
            frame.routeDialog.show();if(window!=null){window.setGravity(Gravity.BOTTOM);window.setLayout(-1,(int)(getResources().getDisplayMetrics().heightPixels*.86));}
            if(foreground)frame.resumeComponents();
            toolbar();
            if(changingFrame){View postTarget=frame.displayRoot();(postTarget!=null?postTarget:frame.scroll).post(restoreViewState);}
            return;
        }
        keepAwake.show(frame,getWindow());
        // A refresh of the screen already on display keeps its views attached:
        // detaching them would destroy a camera or video surface every update.
        syncDisplayRoot(frame);
        if(foreground)frame.resumeComponents();
        if(changingFrame){View postTarget=frame.displayRoot();(postTarget!=null?postTarget:frame.scroll).post(restoreViewState);}
        toolbar(); if(foreground && !frame.busy) watch(frame);
    }
    private void toolbar() {
        if(current==null) return;
        Frame f=current;f.syncSliderInteractivity();f.updateComposerSendState();f.listRenderer.setInteractive(canAct(f));LinearLayout bar=f.modal && f.modalBar!=null?f.modalBar:this.bar;bar.removeAllViews();if(!f.modal)tabs.removeAllViews();
        JSONObject theme = f.screen.optJSONObject("theme");
        int barBg = themeBackgroundColor(theme, background());
        bar.setPadding(dp(8),dp(6),dp(12),dp(6));bar.setMinimumHeight(dp(64));bar.setBackgroundColor(barBg);
        if(stack().size()>1) bar.addView(iconButton("Back","back","native.back",v->back()));
        JSONArray actions=JSON.array(f.screen,"actions");
        for(int i=0;i<actions.length();i++) { JSONObject a=actions.optJSONObject(i); if(a.optBoolean("leading")) bar.addView(actionButton(f,a,false)); }
        TextView title=text(f.screen.optString("title"),18); title.setTypeface(null,Typeface.BOLD); title.setSingleLine(true);title.setEllipsize(android.text.TextUtils.TruncateAt.END);
        if (theme != null) {
            String app = theme.optString("appearance", "");
            if ("dark".equals(app)) title.setTextColor(0xFFF8FAFC);
            else if ("light".equals(app)) title.setTextColor(0xFF111827);
        }
        if(f.screen.optBoolean("largeTitle")) {
            title.setAlpha(f.scroll.getScrollY()>dp(70)?1:0);
            title.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            f.scroll.setOnScrollChangeListener((v,x,y,oldX,oldY)->title.setAlpha(y>dp(70)?1:0));
        }
        bar.addView(title,new LinearLayout.LayoutParams(0,-2,1));
        ArrayList<JSONObject> more=new ArrayList<>();
        boolean primary=false;String primaryID="";
        for(int i=0;i<actions.length();i++){JSONObject a=actions.optJSONObject(i);if(!a.optBoolean("leading") && (primaryID.isEmpty() || a.optBoolean("primary"))){primaryID=a.optString("id");if(a.optBoolean("primary"))break;}}
        for(int i=0;i<actions.length();i++) {
            JSONObject a=actions.optJSONObject(i); if(a.optBoolean("leading")) continue;
            if(a.optString("id").equals(primaryID) && !primary) { bar.addView(actionButton(f,a,true)); primary=true; } else more.add(a);
        }
        if(!more.isEmpty()) {
            Button overflow=iconButton("More actions","more","native.more",v->showActionMenu(v,more,null,()->!f.busy,a->triggerScreenAction(f,a.optString("id")))); overflow.setContentDescription("More actions");overflow.setEnabled(!f.busy && !f.uncertain); bar.addView(overflow);
        }
        if (f.tableView != null) f.tableView.syncInteractive();
        if (f.composerBar != null) f.composerBar.setVisibility(inPictureInPictureMode ? View.GONE : View.VISIBLE);
        JSONArray models=JSON.array(f.screen,"tabs");
        bar.setVisibility(inPictureInPictureMode || isFullBleed(f.screen) ? View.GONE : View.VISIBLE);
        if(f.modal)return;
        tabs.setVisibility(inPictureInPictureMode || models.length()==0?View.GONE:View.VISIBLE);
        tabs.setPadding(dp(12),dp(8),dp(12),dp(8));tabs.setBackgroundColor(appearance.surface());
        for(int i=0;i<models.length();i++) {
            JSONObject tab=models.optJSONObject(i);
            Button b=button(tab.optString("label"),"native.tab."+tab.optString("id"),v->switchTab(tab));
            b.setSelected(tab.optString("id").equals(activeTab)); b.setEnabled(!f.busy);
            int color=b.isSelected()?accent():muted();b.setTextColor(color);b.setTextSize(12);b.setMinHeight(dp(64));b.setGravity(Gravity.CENTER);
            b.setCompoundDrawables(null,appearance.icon(tab.optString("icon"),color,23),null,null);b.setCompoundDrawablePadding(dp(5));
            b.setBackground(appearance.ripple(b.isSelected() ? appearance.selectedPill() : appearance.surface(), 20, 0));
            tabs.addView(b,new LinearLayout.LayoutParams(0,-2,1));
        }
    }
    private Button actionButton(Frame f,JSONObject action,boolean primary) {
        String icon=action.optString("icon"),label=action.optString("label");
        Button b=icon.equals("info")?iconButton(label,icon,"native.action."+action.optString("id"),v->triggerScreenAction(f,action.optString("id"))):button(label,"native.action."+action.optString("id"),v->triggerScreenAction(f,action.optString("id")));
        if(primary) {
            appearance.apply(b,Appearance.Tone.PRIMARY);b.setPadding(dp(18),dp(8),dp(18),dp(8));
            if(icon.equals("compose")){b.setCompoundDrawables(appearance.icon(icon,appearance.onAccent(),20),null,null,null);b.setCompoundDrawablePadding(dp(8));}
        }
        b.setContentDescription(label);b.setEnabled(!f.busy && !f.uncertain && !f.alreadySaved(action.optString("id"),null));return b;
    }
    private ArrayList<Frame> stack() { return stacks.computeIfAbsent(activeTab,k->new ArrayList<>()); }
    public void navigate(String route) {
        if(localRoute(route).isEmpty()) return;
        guard(() -> {
            for(Map.Entry<String,ArrayList<Frame>> entry:stacks.entrySet()) {
                ArrayList<Frame> frames=entry.getValue();
                for(int index=0;index<frames.size();index++) {
                    Frame target=frames.get(index);
                    if(target.retired || !target.screen.optString("route").equals(route))continue;
                    for(int above=index+1;above<frames.size();above++) {
                        Frame pending=frames.get(above);
                        if(pending.busy || pending.uncertain || pending.settling){current.status("Finish the current action before leaving.");return;}
                    }
                    while(frames.size()>index+1)close(frames.remove(frames.size()-1));
                    cancelOpen();activeTab=entry.getKey();show(target);refresh(target);return;
                }
            }
            open(route,new LinkedHashMap<>(),"push",null);
        },true);
    }
    private void switchTab(JSONObject tab) {
        String id=tab.optString("id"); int choice=++tabChoice;
        if(id.equals(activeTab)) {
            // Choosing the visible tab means staying, so an open on its way is dropped.
            cancelAskedOpen();
            return;
        }
        guard(() -> {
            if(choice!=tabChoice) return;
            cancelOpen(); ArrayList<Frame> stack=stacks.get(id);
            // The tab changes when its first screen arrives, so an open that fails leaves this one.
            if(stack==null || stack.isEmpty()) open(tab.optString("route"),new LinkedHashMap<>(),"push",null,id);
            else { activeTab=id; stack.get(stack.size()-1).recovered=false;show(stack.get(stack.size()-1)); refresh(current); }
        });
    }
    @Override public void onBackPressed() { if(services.back()) return; back(); }
    private void back() {
        guard(() -> {
            ArrayList<Frame> stack=stack();
            if(stack.size()<=1) { finish(); return; }
            close(stack.remove(stack.size()-1)); show(stack.get(stack.size()-1)); refresh(current);
        });
    }
    private void guard(Runnable continuation) {
        guard(continuation,false);
    }
    private void guard(Runnable continuation,boolean forward) {
        Frame f=current;
        if(f==null) { continuation.run(); return; }
        if(f.busy || f.uncertain || presentation!=null || services.busy()) { f.status("Finish the current action before leaving."); return; }
        // Withdraw the pending action before the departure checkpoint races its read.
        if (f.actionOpen != null) cancelAskedOpen();
        long revision=f.revision;
        checkpoint(f, reply -> {
            if(f!=current || destroyed)return;
            if(revision!=f.revision){guard(continuation,forward);return;}
            if(error(reply,f)) return;
            JSONObject editor=reply.optJSONObject("editor");
            if(editor==null || editor.optBoolean("canLeave")) { continuation.run(); return; }
            if(forward && editor.optBoolean("draftStored") && !editor.optBoolean("pending") && !editor.optBoolean("unknown")){continuation.run();return;}
            if(editor.optBoolean("pending") || editor.optBoolean("unknown")) { f.status("The save outcome is not confirmed. Check the saved notes before leaving."); return; }
            JSONObject draft=f.screen.optJSONObject("form").optJSONObject("draft");
            if(draft==null) {
                if(f.screen.has("protection"))new AlertDialog.Builder(this).setTitle("Discard unsaved protected text?")
                    .setMessage("Protected drafts stay in memory and are cleared when the app goes to the background.")
                    .setNegativeButton("Keep editing",(d,w)->{}).setPositiveButton("Discard changes",(d,w)->leave(f,"discard",continuation)).show();
                else f.status("Save your changes before leaving.");
                return;
            }
            new AlertDialog.Builder(this).setTitle(draft.optString("title")).setMessage(draft.optString("message"))
                .setNegativeButton(draft.optString("keepEditing"),(d,w)->{})
                .setNeutralButton(draft.optString("discard"),(d,w)->leave(f,"discard",continuation))
                .setPositiveButton(draft.optString("keepDraft"),(d,w)->leave(f,"keep",continuation)).show();
        });
    }
    private void leave(Frame f,String choice,Runnable continuation) {
        long revision=f.revision;
        f.settling=true;
        JSONObject request=request(f,"leave"); put(request,"choice",choice);
        shortCall(request,reply->{f.settling=false;if(error(reply,f))return; f.adoptEditor(reply,revision); if(f.revision!=revision){f.status("Your text changed. Choose Back again to review the draft.");checkpoint(f,null);return;}if(reply.optJSONObject("editor")==null || reply.optJSONObject("editor").optBoolean("canLeave")) continuation.run(); });
    }
    private void checkpoint(Frame f,Consumer<JSONObject> done) {
        if(f==null || f.retired || f.instance.isEmpty() || destroyed) return;
        if(f.settling) { f.checkpointDeferred=true; if(done!=null) f.status("Wait for the current action to finish."); return; }
        main.removeCallbacks(f.checkpointTask);
        long revision=f.revision; JSONObject request=request(f,"checkpoint");
        shortCall(request,reply->{ f.adoptEditor(reply,revision); if(done!=null) done.accept(reply); });
    }
    private void refresh(Frame f) {
        if(f==null || f.busy || f!=current || !foreground) return;
        if(f.screen.has("form")) {
            long revision=f.revision;String instance=f.instance;String route=f.screen.optString("route"),values=new JSONObject(f.values).toString();
            workers.execute(()->{try{JSONObject response=new JSONObject(backend.render(route,values));main.post(()->{
                JSONObject updated = response.optJSONObject("screen");
                if (destroyed || f != current || f.busy || revision != f.revision || !instance.equals(f.instance) || updated == null) return;
                if (!sameComposerDraft(f.screen, updated)) { f.status(COMPOSER_CHANGED); return; }
                f.screen = updated;
                f.update();
                toolbar();
            });}catch(Exception e){main.post(()->{if(f==current)f.status("The attachment list could not refresh. Your text is still here.");});}});
            return;
        }
        String route = f.screen.optString("route");
        Map<String,String> query = new LinkedHashMap<>(f.values);
        Map<String,String> screenQuery = JSON.values(f.screen.optJSONObject("values"));
        JSONObject table = f.screen.optJSONObject("table");
        JSONObject selection = table == null ? null : table.optJSONObject("selection");
        if (selection != null) {
            String key = selection.optString("key");
            query.remove(key);
            screenQuery.remove(key);
        }
        if (!f.recovered && !f.instance.isEmpty() && query.equals(screenQuery)) {
            String instance = f.instance;
            long revision = f.revision;
            int generation = privacyGeneration;
            if (tryRefreshView(f, route, query, instance, revision, generation)) {
                return;
            }
            JSONObject req = JSON.object("kind", "render-screen", "connection", connection, "instance", instance, "revision", revision);
            shortCall(req, reply -> {
                if (destroyed || generation != privacyGeneration || navigationPending || f != current || f.busy || f.retired
                        || revision != f.revision || !instance.equals(f.instance)) {
                    return;
                }
                JSONObject updated = reply.optJSONObject("screen");
                if (reply.has("error") || updated == null || updated.has("form") || updated.has("protection") != f.screen.has("protection")
                        || !sameComposerDraft(f.screen, updated)) {
                    open(route, query, "refresh", f);
                    return;
                }
                f.screen = updated;
                f.viewRevision = reply.optLong("viewRevision");
                f.values = JSON.values(updated.optJSONObject("values"));
                JSONObject live = updated.optJSONObject("live");
                f.dataVersion = live == null ? "" : reply.optString("dataVersion", live.optString("version"));
                f.update();
                toolbar();
                stopWatch();
                if (foreground && !f.busy) watch(f);
            });
            return;
        }
        open(route,query,"refresh",f);
    }
    private static final String COMPOSER_CHANGED = "The message destination changed. Copy any unsent text before you reopen this screen.";
    private static String composerDraftKey(JSONObject composer) {
        return composer == null ? "" : composer.optString("draftKey");
    }
    private static boolean sameComposerDraft(JSONObject previous, JSONObject updated) {
        return composerDraftKey(previous.optJSONObject("composer")).equals(composerDraftKey(updated.optJSONObject("composer")));
    }
    private boolean interactionsAllowed(Frame f) {
        return !destroyed && f == current && !f.retired && !f.busy && !f.settling
            && !f.uncertain && !navigationPending && presentation == null && !services.busy();
    }
    private boolean canAct(Frame f) {
        return f==current && !f.busy && !f.uncertain && !navigationPending && presentation==null && !services.busy();
    }
    private void action(Frame f,String action,Map<String,String> extra) {
        action(f,action,extra,null);
    }
    private void action(Frame f,String action,Map<String,String> extra,Runnable rejected) {
        action(f, action, extra, null, rejected);
    }
    private void action(Frame f,String action,Map<String,String> extra,Runnable accepted,Runnable rejected) {
        // An action the screen cannot take now is refused like one Go refuses.
        if(!canAct(f)) { if(rejected!=null)rejected.run(); return; }
        JSONObject extras=JSON.object("action",action);
        mutate(f,"action",extras,extra,null,rejected,null,null,accepted);
    }
    @Override public boolean leftSinceAction() { return leftSinceAction; }
    @Override public String lastActionID() { return lastActionID; }
    private void triggerScreenAction(Frame f, String actionId) {
        runWithFlushedComponents(f, actionId, () -> action(f, actionId, null));
    }
    private void runWithFlushedComponents(Frame f, String actionId, Runnable dispatch) {
        if (!canAct(f)) return;
        if (!isCommitAction(f, actionId) || f.components.isEmpty()) {
            dispatch.run();
            return;
        }
        final long originGeneration = foregroundGeneration;
        final String originInstance = f.instance;
        f.busy = true;
        toolbar();
        flushFrameComponents(f, 0, ok -> {
            f.busy = false;
            boolean stillValid = Boolean.TRUE.equals(ok) && foreground && !destroyed && !isFinishing()
                && f == current && !f.retired
                && originGeneration == foregroundGeneration && originInstance.equals(f.instance);
            if (!stillValid) {
                if (f == current && !f.retired && !destroyed) toolbar();
                if (!Boolean.TRUE.equals(ok) && !f.retired && !destroyed) {
                    f.status("Could not save changes before continuing.");
                }
                return;
            }
            dispatch.run();
        });
    }
    private boolean isCommitAction(Frame f, String action) {
        JSONArray actions = JSON.array(f.screen, "actions");
        for (int i = 0; i < actions.length(); i++) {
            JSONObject a = actions.optJSONObject(i);
            if (a != null && action.equals(a.optString("id")) && a.optBoolean("commit", false)) return true;
        }
        JSONObject composer = f.screen.optJSONObject("composer");
        return composer != null && !composer.optBoolean("disabled", false) && action.equals(composer.optString("action"));
    }
    private void flushFrameComponents(Frame f, int pass, Consumer<Boolean> done) {
        final int maxPasses = 4;
        List<Extensions.Component> targets = new ArrayList<>();
        for (ComponentSlot slot : f.components.values()) {
            if (pass == 0 || slot.component.needsFlush()) targets.add(slot.component);
        }
        if (targets.isEmpty()) { done.accept(true); return; }
        flushComponentAt(f, targets, 0, pass, maxPasses, done);
    }
    private void flushComponentAt(Frame f, List<Extensions.Component> targets, int index, int pass, int maxPasses, Consumer<Boolean> done) {
        if (index >= targets.size()) {
            boolean stillDirty = false;
            for (ComponentSlot slot : f.components.values()) {
                if (slot.component.needsFlush()) { stillDirty = true; break; }
            }
            if (!stillDirty) { done.accept(true); return; }
            if (pass + 1 < maxPasses) { flushFrameComponents(f, pass + 1, done); return; }
            done.accept(false);
            return;
        }
        targets.get(index).flush(ok -> {
            if (!Boolean.TRUE.equals(ok)) { done.accept(false); return; }
            flushComponentAt(f, targets, index + 1, pass, maxPasses, done);
        });
    }
    BooleanSupplier foregroundAction(Object owner, long generation) {
        Frame frame = current;
        if (frame == null || owner != frame) return () -> false;
        String instance = frame.instance;
        return () -> foreground && !destroyed && !isFinishing() && !navigationPending
                && frame == current && !frame.retired && instance.equals(frame.instance) && generation == foregroundGeneration;
    }
    private boolean clipboardWindowFocused(Frame f) {
        return foreground && !destroyed && !isFinishing() && f == current && !f.retired
            && !navigationPending && presentation == null && f.displayRoot().isAttachedToWindow() && f.displayRoot().hasWindowFocus();
    }
    private ClipboardAccess.Owner clipboardOwner(Frame f) {
        if (!clipboardWindowFocused(f)) return null;
        long generation = clipboardGeneration;
        String instance = f.instance;
        return new ClipboardAccess.Owner(() -> generation == clipboardGeneration,
            () -> instance.equals(f.instance) && clipboardWindowFocused(f));
    }

    private void mutate(Frame f,String kind,JSONObject extras,Map<String,String> extra,Runnable accepted,Runnable rejected) {
        mutate(f,kind,extras,extra,accepted,rejected,null);
    }
    private void mutate(Frame f,String kind,JSONObject extras,Map<String,String> extra,Runnable accepted,Runnable rejected,Long brightnessReceipt) {
        mutate(f,kind,extras,extra,accepted,rejected,brightnessReceipt,null);
    }
    private void mutate(Frame f,String kind,JSONObject extras,Map<String,String> extra,Runnable accepted,Runnable rejected,Long brightnessReceipt,Long orientationReceipt) {
        mutate(f,kind,extras,extra,accepted,rejected,brightnessReceipt,orientationReceipt,null);
    }
    // accepted runs at admission. Wait for the read-only complete reply
    // before running settledAccepted since the handler can still reject.
    private void mutate(Frame f,String kind,JSONObject extras,Map<String,String> extra,Runnable accepted,Runnable rejected,Long brightnessReceipt,Long orientationReceipt,Runnable settledAccepted) {
        if(f.busy || f.retired || destroyed)return;
        if ("action".equals(kind) && f.alreadySaved(extras.optString("action"), extra)) {
            discardQueuedViewActions(f);
            if (rejected != null) rejected.run();
            return;
        }
        if("action".equals(kind))leftSinceAction=!foreground;
        // A pause or screen change ends the action's foreground authority.
        boolean activeWindow = foreground && (android.os.Build.VERSION.SDK_INT < 29 || topResumed);
        long actionGeneration = activeWindow && "action".equals(kind) ? foregroundGeneration : -1;
        KeepAwake.Scope scope=keepAwake.capture(f);
        Submission submission = "action".equals(kind) || f.continuation == null
                ? new Submission(f, extras.optString("action"), extra, actionGeneration) : f.continuation;
        submission.beginResult(extras, foregroundGeneration);
        // Keep the originating focus period through Go admission and result settlement.
        long generation = brightnessReceipt == null ? eligibleBrightnessGeneration(f) : brightnessReceipt;
        ClipboardAccess.Owner clipboardOwner = kind.equals("action") ? clipboardOwner(f) : null;
        long orientationLease = orientationReceipt == null
            ? orientation.actionLease("action".equals(kind) && orientationForeground(f))
            : orientationReceipt;
        f.busy=true; stopWatch(); toolbar(); main.removeCallbacks(f.checkpointTask);
        String id=UUID.randomUUID().toString(); JSONObject req=request(f,kind); put(req,"requestId",id);
        if ("action".equals(kind)) lastActionID=id;
        final Map<String,Long> sentSecure="action".equals(kind)?f.attachSecureValues(req.optJSONObject("values")):Collections.emptyMap();
        if(extra!=null) { JSONObject values=req.optJSONObject("values"); for(Map.Entry<String,String> e:extra.entrySet())put(values,e.getKey(),e.getValue()); }
        Iterator<String> keys=extras.keys(); while(keys.hasNext()) {String key=keys.next(); put(req,key,extras.opt(key));}
        workers.execute(() -> {
            JSONObject reply;
            try { reply=command(req); } catch(Exception e) { reply=JSON.object("error",JSON.object("code","unknown","message","The operation outcome is unknown. It was not retried.")); }
            final JSONObject result=reply;
            main.post(() -> {
                if(destroyed || f.retired)return;
                if(!result.has("response")) {
                    JSONObject unknown=result.optJSONObject("error");
                    if(unknown!=null && unknown.optString("code").equals("validation") && (kind.equals("service-result") || kind.equals("file-result"))){
                        String key=kind.equals("service-result")?"serviceResult":"fileResult";JSONObject value=extras.optJSONObject(key);
                        if(value!=null && value.optString("status").equals("completed")){f.busy=false;JSONObject failure=JSON.copy(extras);put(failure,key,JSON.object("status","failed"));mutate(f,kind,failure,null,null,null,brightnessReceipt,orientationReceipt);return;}
                    }
                    if(unknown!=null && unknown.optString("code").equals("unknown")){
                        f.settling=true;
                        JSONObject recovery=request(f,"complete");put(recovery,"requestId",id);long recoveredRevision=f.revision;
                        shortCall(recovery,settled->{
                            if (!f.retired) {
                                f.busy=false;f.settling=false;f.adoptEditor(settled,recoveredRevision);
                                if (resolvedAfterCommit(submission, settled)) {
                                    f.clearSubmittedSecure(sentSecure);
                                    if (accepted != null) accepted.run();
                                    savedWithoutNavigation(f, submission, settled, settledAccepted);
                                } else if(settled.has("error") || !settled.has("response")){
                                    f.continuation = null;
                                    submission.guardRetry(f);
                                    f.uncertain=true;f.status("The operation outcome is unknown. It was not retried. Reopen the app and inspect your saved data.");discardQueuedViewActions(f);if(rejected!=null)rejected.run();
                                } else {
                                    f.clearSubmittedSecure(sentSecure);
                                    if(accepted!=null)accepted.run();
                                    if(settledAccepted!=null && composerSettledAccepted(settled))settledAccepted.run();
                                    JSONObject response=settled.optJSONObject("response");
                                    fenceNavigation(f,response,settled,recoveredRevision,req,submission);
                                    applyMutation(f,response,settled,req,actionGeneration,generation,brightnessReceipt!=null,scope,clipboardOwner,orientationLease,orientationReceipt!=null);
                                    if(f.checkpointDeferred) { f.checkpointDeferred=false; checkpoint(f,null); }
                                }
                                toolbar();
                            }
                        });
                        return;
                    }
                    f.busy=false; f.adoptEditor(result,req.optLong("revision"));
                    JSONObject directErr = result.optJSONObject("error");
                    if (resolvedAfterCommit(submission, result) && (!"respond".equals(kind) || directErr == null || !"validation".equals(directErr.optString("code")))) {
                        if ("respond".equals(kind) && accepted != null) accepted.run();
                        savedWithoutNavigation(f, submission, result, settledAccepted);
                        return;
                    }
                    error(result,f);
                    if(directErr!=null && directErr.optString("code").equals("unknown")) {
                        f.continuation = null;
                        submission.guardRetry(f);
                        f.uncertain=true;
                    }
                    if(rejected!=null)rejected.run(); toolbar(); return;
                }
                f.clearSubmittedSecure(sentSecure);
                if(accepted!=null)accepted.run();
                f.settling=true;
                JSONObject complete=request(f,"complete"); put(complete,"requestId",id); long revision=f.revision;
                shortCall(complete,settled->{
                    if(f.retired)return;
                    f.busy=false;f.settling=false; f.adoptEditor(settled,revision); toolbar();
                    if (resolvedAfterCommit(submission, settled)) {
                        savedWithoutNavigation(f, submission, settled, settledAccepted);
                        return;
                    }
                    if(error(settled,f)) {
                        JSONObject err=settled.optJSONObject("error");
                        if(err!=null && (err.optString("code").equals("transport") || err.optString("code").equals("unknown"))) {
                            f.continuation = null;
                            submission.guardRetry(f);
                            f.uncertain=true;
                        }
                        if(rejected!=null)rejected.run();toolbar();return;
                    }
                    if(settledAccepted!=null){if(composerSettledAccepted(settled))settledAccepted.run();else if(rejected!=null)rejected.run();}
                    JSONObject response=settled.optJSONObject("response");
                    fenceNavigation(f,response,settled,revision,req,submission);
                    if(response!=null) applyMutation(f,response,settled,req,actionGeneration,generation,brightnessReceipt!=null,scope,clipboardOwner,orientationLease,orientationReceipt!=null);
                    if(f.checkpointDeferred) { f.checkpointDeferred=false; checkpoint(f,null); }
                    if(f==current && !f.busy && presentation==null && !services.busy())watch(f);
                });
            });
        });
    }
    // A draft or navigation failure can follow a confirmed write. Only the
    // explicit receipt proves that the handler succeeded despite the error.
    private static boolean committedError(JSONObject reply) {
        return Boolean.TRUE.equals(reply.opt("committed")) && reply.optJSONObject("error") != null;
    }
    private static boolean resolvedAfterCommit(Submission submission, JSONObject reply) {
        if (committedError(reply)) return true;
        if (!submission.saved) return false;
        JSONObject err = reply.optJSONObject("error");
        if (err == null) return false;
        String code = err.optString("code");
        return !"unknown".equals(code) && !"transport".equals(code) && !"stale".equals(code);
    }
    private void savedWithoutNavigation(Frame f, Submission submission, JSONObject reply, Runnable settledAccepted) {
        f.continuation = null;
        submission.saved = true;
        submission.guardRetry(f);
        if (settledAccepted != null) settledAccepted.run();
        discardQueuedViewActions(f);
        JSONObject response = reply.optJSONObject("response");
        JSONObject saved = response == null ? null : response.optJSONObject("saved");
        if (saved != null) put(f.screen, "route", saved.optString("route"));
        if (f.checkpointDeferred || submission.revision != f.revision) {
            f.checkpointDeferred = false;
            checkpoint(f, null);
        }
        f.status("Saved. " + reply.optJSONObject("error").optString("message", "The current screen is still open."));
        toolbar();
    }
    private void fenceNavigation(Frame f,JSONObject response,JSONObject reply,long sentRevision,JSONObject sent,Submission submission){
        if (response != null) {
            submission.completed(response, reply, foregroundGeneration);
            f.continuation = response.has("service") || response.has("files") || response.has("presentation") ? submission : null;
        }
        if (f.revision != sentRevision && f.screen.has("form")) {
            if(response!=null && response.has("saved") && response.has("announcement"))put(response,"announcement","Your latest changes are still a draft.");
            if(response!=null && response.has("navigation")){
                response.remove("navigation");
                ack(sent,JSON.values(reply.optJSONObject("effectIds")).get("navigation"),"navigation/v1","cancelled");
                f.status("Your latest changes are still a draft.");
            }
            f.checkpointDeferred=false;
            checkpoint(f,null);
            return;
        }
        JSONObject nav = response == null ? null : response.optJSONObject("navigation");
        if (nav == null) return;
        String kind = nav.optString("kind");
        if (kind.equals("push") || kind.equals("sheet") || kind.equals("replace")) {
            f.actionOpen = new ActionOpen(f, sent, reply, kind.equals("replace"), submission);
            // Activity results can settle just before onResume. Opening and
            // mounting still require the activity to be in the foreground.
            if (!f.actionOpen.eligible()) f.actionOpen.settle("cancelled");
        }
    }
    private long eligibleBrightnessGeneration(Frame frame) {
        return frame == current && !frame.modal && foreground && hasWindowFocus() && !navigationPending && !isFinishing()
                ? services.brightness.generation() : WindowBrightness.INELIGIBLE;
    }
    // A brightness request runs only while the focus period that admitted it lasts.
    private void applyBrightness(Frame f,JSONObject brightness,String id,long generation) {
        long admitted = generation == eligibleBrightnessGeneration(f) ? generation : WindowBrightness.INELIGIBLE;
        services.runBrightness(brightness, admitted, result ->
                mutate(f,"service-result",JSON.object("serviceId",id,"serviceResult",result),null,null,null,admitted));
    }
    // The pause that deferred this reply ended its brightness focus period.
    private void applyDeferred(Frame frame) {
        JSONObject response=frame.deferredResponse,reply=frame.deferredReply;
        frame.deferredResponse=null;frame.deferredReply=null;
        // This reply was deferred across a pause, which ended its keep-awake scope.
        apply(frame,response,reply,-1,WindowBrightness.INELIGIBLE,false,null,null,ScreenOrientation.INELIGIBLE,false);
    }

    private void apply(Frame f,JSONObject response,JSONObject reply,long actionGeneration,long generation,boolean brightnessResult,KeepAwake.Scope scope,ClipboardAccess.Owner clipboardOwner,long orientationLease,boolean orientationReceipt) {
        if(f.retired)return;
        if (orientationReceipt && (!orientationForeground(f) || !orientation.owns(orientationLease))) {
            Map<String,String> ids = JSON.values(reply.optJSONObject("effectIds"));
            ack(reply,ids.get("announcement"),"announcement/v1","cancelled");
            ack(reply,ids.get("haptic"),"haptics/v1","cancelled");
            return;
        }
        if (brightnessResult && response.has("announcement") &&
                (generation == WindowBrightness.INELIGIBLE || generation != eligibleBrightnessGeneration(f))) {
            // The service receipt still settles in Go after the window override ends.
            response.remove("announcement");
            String id = JSON.values(reply.optJSONObject("effectIds")).get("announcement");
            ack(reply,id,"announcement/v1","cancelled");
        }
        JSONObject service = response.optJSONObject("service");
        boolean clipboardOwned = ClipboardAccess.requiresOwner(service);
        // Settle an admitted clipboard read or image write even if its window was hidden while Go ran.
        // A later resume cannot grant focus to that old action.
        if (clipboardOwned && (clipboardOwner == null || !clipboardOwner.ownsWindow())) {
            settleService(f,reply.optString("serviceId"),ClipboardAccess.cancelled(service));
            return;
        }
        JSONObject files = response.optJSONObject("files");
        if (!foreground && files != null && (files.has("multiPick") || files.has("folderPick") || files.has("mediaPick"))) {
            String id = reply.optString("fileId");
            services.files(id, files, false, null, result -> mutate(f, "file-result", JSON.object("fileId", id, "fileResult", result), null, null, null));
            return;
        }
        if (!foreground && StreamShare.handles(service)) {
            String id = reply.optString("serviceId");
            services.cancelUnstartedStreamShare(id);
            settleService(f, id, Services.outcome("cancelled", "File sharing cancelled."));
            return;
        }
        if(!foreground){f.deferredResponse=response;f.deferredReply=reply;return;}
        JSONObject saved=response.optJSONObject("saved");
        if(saved!=null)put(f.screen,"route",saved.optString("route"));
        long composerGeneration = f.composerGeneration;
        JSONObject update=response.optJSONObject("screen");
        if(update!=null) { f.screen=update; f.viewRevision=0; if(!f.screen.has("form"))f.values=JSON.values(update.optJSONObject("values")); f.update(); toolbar(); }
        Map<String,String> effects=JSON.values(reply.optJSONObject("effectIds"));
        if(response.has("haptic")) { f.displayRoot().performHapticFeedback(android.os.Build.VERSION.SDK_INT>=30?android.view.HapticFeedbackConstants.CONFIRM:android.view.HapticFeedbackConstants.VIRTUAL_KEY); ack(reply,effects.get("haptic"),"haptics/v1","completed"); }
        if(response.has("announcement")) { f.status(response.optString("announcement"));f.displayRoot().announceForAccessibility(response.optString("announcement")); ack(reply,effects.get("announcement"),"announcement/v1","completed"); }
        if (response.has("composerInsert") && composerGeneration == f.composerGeneration
                && f.instance.equals(reply.optString("instance", f.instance))) f.insertIntoComposer(response.optJSONObject("composerInsert"));
        if(response.has("share")) services.shareText(response.optString("share"),result->ack(reply,effects.get("share"),"share/v1",result.optString("status")));
        JSONObject nav=response.optJSONObject("navigation");
        if(nav!=null) {
            String kind=nav.optString("kind");
            if(kind.equals("pop") || kind.equals("dismiss")) {
                ArrayList<Frame> stack=stack();
                if (stack.size()>1) {
                    Frame previous=stack.remove(stack.size()-1);
                    show(stack.get(stack.size()-1));
                    ack(reply,effects.get("navigation"),"navigation/v1","completed");
                    close(previous);
                    refresh(current);
                } else ack(reply,effects.get("navigation"),"navigation/v1","cancelled");
            } else if(kind.equals("refresh")) {
                refresh(f);
                ack(reply,effects.get("navigation"),"navigation/v1","completed");
            } else if(kind.equals("root")) open(nav.optString("route"),new LinkedHashMap<>(),kind,null);
            else if (f.actionOpen != null) {
                open(nav.optString("route"), new LinkedHashMap<>(), kind, null, "", f.actionOpen);
            }
        }
        if(response.has("presentation")) present(f,response.optJSONObject("presentation"),reply.optString("presentationId"));
        boolean admittedAction = f==current && actionGeneration==foregroundGeneration;
        if(response.has("files")) {
            String id=reply.optString("fileId");
            services.files(id,response.optJSONObject("files"),admittedAction,f==current?f:null,
                result -> mutate(f,"file-result",JSON.object("fileId",id,"fileResult",result),null,
                    ()->services.fileSettled(id),()->services.fileSettled(id)));
        }
        if(service!=null) {
            JSONObject brightness = service.optJSONObject("brightness");
            String id = reply.optString("serviceId");
            if (StreamShare.handles(service)) {
                services.runStreamShare(id, service.optJSONObject("share"), admittedAction, f==current?f:null, result ->
                    settleService(f, id, result));
            } else if (brightness == null) {
                Long lease = service.has("orientation")
                    ? (orientationForeground(f) ? orientationLease : ScreenOrientation.INELIGIBLE)
                    : null;
                services.run(service,admittedAction,f==current?f:null,scope,clipboardOwner,lease == null ? ScreenOrientation.INELIGIBLE : lease,actionGeneration,result ->
                    settleService(f,reply.optString("serviceId"),result,lease));
            } else if (!id.isEmpty()) applyBrightness(f,brightness,id,generation);
        }
        if(orientationReceipt || nav!=null || f.screen.has("form") || response.has("screen") || response.has("presentation") || response.has("files") || response.has("service") || response.has("share")) {
            discardQueuedViewActions(f);
        } else if (drainQueuedViewAction(f)) {
            return;
        }
        if(!orientationReceipt && nav==null && !f.screen.has("form") && !response.has("screen") && !response.has("presentation") && !response.has("files") && !response.has("service"))refresh(f);
    }
    private void applyMutation(Frame frame, JSONObject response, JSONObject reply, JSONObject sent, long actionGeneration, long generation,
            boolean brightnessResult, KeepAwake.Scope scope, ClipboardAccess.Owner clipboardOwner, long orientationLease, boolean orientationReceipt) {
        JSONObject service = response.optJSONObject("service");
        if (service != null && service.has("handoff")) {
            String id = reply.optString("serviceId");
            if (frame.retired || !frame.instance.equals(sent.optString("instance")) ||
                    id.isEmpty() || id.equals(frame.lastHandoff)) return;
            frame.lastHandoff = id;
            // Leaving the foreground invalidates the initiating action even if the activity has resumed.
            if (!"action".equals(sent.optString("kind")) || frame != current || navigationPending ||
                    frame.revision != sent.optLong("revision") || actionGeneration != foregroundGeneration ||
                    !foreground || !hasWindowFocus() || isFinishing()) {
                settleService(frame, id, SystemHandoff.inactive());
                return;
            }
        }
        if (service != null && service.has("audioRoute")) {
            String id = reply.optString("serviceId");
            if (frame.retired || !frame.instance.equals(sent.optString("instance")) ||
                    id.isEmpty() || id.equals(frame.lastAudioRoute)) return;
            frame.lastAudioRoute = id;
            // Leaving the foreground invalidates the initiating action even if the activity has resumed.
            if (!"action".equals(sent.optString("kind")) || frame != current || navigationPending ||
                    frame.revision != sent.optLong("revision") || actionGeneration != foregroundGeneration ||
                    !foreground || destroyed || isFinishing()) {
                settleService(frame, id, AudioObserver.cancelled());
                return;
            }
        }
        apply(frame, response, reply, actionGeneration, generation, brightnessResult, scope, clipboardOwner, orientationLease, orientationReceipt);
    }
    private void settleService(Frame f,String id,JSONObject result) {
        settleService(f,id,result,null);
    }
    private void settleService(Frame f,String id,JSONObject result,Long orientationReceipt) {
        mutate(f,"service-result",JSON.object("serviceId",id,"serviceResult",result),null,null,null,null,orientationReceipt);
    }
    private void ack(JSONObject action,String id,String capability,String status) {
        ack(action.optString("instance"), action.optString("requestId"), id, capability, status);
    }
    private void ack(String instance,String requestId,String id,String capability,String status) {
        if(id==null || id.isEmpty())return;
        shortCall(JSON.object("kind","ack","connection",connection,"instance",instance,"requestId",requestId,"revision",0,
                "receipt",JSON.object("id",id,"capability",capability,"status",status)),r->{});
    }
    private void present(Frame f,JSONObject model,String id) {
        LinearLayout body=column(); body.setPadding(dp(20),dp(8),dp(20),dp(12));
        if(!model.optString("message").isEmpty())body.addView(text(model.optString("message"),16));
        LinkedHashSet<String> selected=new LinkedHashSet<>(); JSONObject selection=model.optJSONObject("selection");
        JSONArray initial=selection==null?new JSONArray():JSON.array(selection,"selected"); for(int i=0;i<initial.length();i++)selected.add(initial.optString(i));
        List<CompoundButton> optionViews=new ArrayList<>();
        JSONArray options=selection==null?new JSONArray():JSON.array(selection,"options");
        for(int i=0;i<options.length();i++) {
            JSONObject option=options.optJSONObject(i); String key=option.optString("id");
            CompoundButton button=selection.optBoolean("multiple")?new CheckBox(this):new RadioButton(this);
            button.setText(option.optString("label")+(option.optString("detail").isEmpty()?"":"\n"+option.optString("detail"))); button.setTextColor(ink());
            button.setChecked(selected.contains(key)); button.setEnabled(!option.optBoolean("disabled")); identify(button,"native.presentation.option."+key);
            button.setOnClickListener(v->{
                if(!selection.optBoolean("multiple")) { selected.clear(); for(CompoundButton b:optionViews) b.setChecked(b==button); }
                if(button.isChecked())selected.add(key); else selected.remove(key);
            }); optionViews.add(button);body.addView(button);
        }
        TextView message=text("",14); body.addView(message);
        ScrollView scroller=new ScrollView(this);scroller.addView(body);
        AlertDialog dialog=new AlertDialog.Builder(this).setTitle(model.optString("title")).setView(scroller).create();
        dialog.setCancelable(model.optBoolean("dismissible")); dialog.setCanceledOnTouchOutside(model.optBoolean("dismissible"));
        Consumer<String> respond=choice->{
            if(f.busy || f.retired || presentation!=dialog)return;
            JSONObject extra=JSON.object("presentationId",id,"choice",choice,"selected",new JSONArray(selected));
            mutate(f,"respond",extra,null,()->{ dismissPresentation(dialog); f.syncSliderInteractivity();f.listRenderer.setInteractive(canAct(f)); },()->{ JSONObject err=f.lastError; message.setText(err==null?"The choice could not be confirmed.":err.optString("message")); });
        };
        JSONArray choices=JSON.array(model,"choices");
        for(int i=0;i<choices.length();i++) { JSONObject choice=choices.optJSONObject(i); Button b=button(choice.optString("label"),"native.presentation.choice."+choice.optString("id"),v->respond.accept(choice.optString("id"))); b.setEnabled(!choice.optBoolean("disabled")); body.addView(b); }
        dialog.setOnCancelListener(d->{
            if(presentation!=dialog)return;
            respond.accept("");
            dismissPresentation(dialog);
            f.syncSliderInteractivity();f.listRenderer.setInteractive(canAct(f));
        });
        clipboardGeneration++;
        presentation=dialog; presentationOwner=f;
        f.syncSliderInteractivity(); f.listRenderer.setInteractive(false); dialog.show();if(model.optString("kind").equals("sheet") && dialog.getWindow()!=null){dialog.getWindow().setGravity(Gravity.BOTTOM);dialog.getWindow().setLayout(-1,-2);}identify(scroller,"native.presentation");
    }
    private void stopWatch() { watchGeneration++; }
    private void watch(Frame f) {
        // An open replaces this instance and watches the new one when it settles.
        // Watching the old one meanwhile is refused and leaves an error on screen.
        if(navigationPending || destroyed || !foreground || f!=current || f.busy || presentation!=null || services.busy() || f.screen.has("form") || f.dataVersion.isEmpty() || f.watching)return;
        int generation=watchGeneration; String instance=f.instance; JSONObject req=request(f,"watch");
        JSONObject query=new JSONObject(),list=f.screen.optJSONObject("list");
        if(list!=null){String search=list.optString("searchKey");if(!search.isEmpty())put(query,search,f.values.getOrDefault(search,""));JSONArray filters=JSON.array(list,"filters");for(int i=0;i<filters.length();i++){JSONObject field=filters.optJSONObject(i);put(query,field.optString("key"),f.values.getOrDefault(field.optString("key"),field.optString("value")));}JSONObject paging=list.optJSONObject("paging");if(paging!=null)put(query,paging.optString("key"),f.values.getOrDefault(paging.optString("key"),""));}
        put(req,"values",query);
        put(req,"dataVersion",f.dataVersion); f.watching=true;
        watches.execute(()->{
            JSONObject reply;
            try { reply=command(req); } catch(Exception e) { reply=JSON.object("error",JSON.object("code","transport","message","Live updates stopped. Use Refresh to try again.")); }
            final JSONObject result=reply;
            main.post(()->{
                f.watching=false;
                if(destroyed || !foreground || f!=current || generation!=watchGeneration || !instance.equals(f.instance)) { if(f==current && foreground)watch(f); return; }
                JSONObject err=result.optJSONObject("error");
                if(err!=null) {
                    String code=err.optString("code");
                    if((code.equals("stale") || code.equals("expired")) && !f.recovered) { f.recovered=true; f.recoveringSavedActions=true; refresh(f); }
                    else if(!code.equals("cancelled"))f.status(err.optString("message"));
                    return;
                }
                if(result.optBoolean("changed")) { f.recovered=false; f.recoveringSavedActions=true; refresh(f); }
                else { f.dataVersion=result.optString("dataVersion",f.dataVersion); main.postDelayed(()->watch(f),100); }
            });
        });
    }
    private boolean error(JSONObject reply,Frame f) {
        JSONObject err=reply.optJSONObject("error"); if(err==null)return false;
        if(f!=null){ discardQueuedViewActions(f); f.lastError=err; String message=err.optString("message","The action failed."); f.status(message); JSONObject fields=err.optJSONObject("fields");
            if(fields!=null && (!reply.has("revision") || reply.optLong("revision")==f.revision)) f.showFieldErrors(message,fields);
        }else failure(err.optString("message"),null);
        return true;
    }
    private static final int MAX_QUEUED_VIEW_ACTIONS = 128;
    private static final class QueuedViewAction {
        final String action;
        final Map<String, String> extra;
        final long generation;
        final String instance;
        /** Puts back what the view tree showed early for this action; null when it showed nothing. */
        final Runnable accepted;
        final Runnable undo;
        QueuedViewAction(String action, Map<String, String> extra, long generation, String instance, Runnable accepted, Runnable undo) {
            this.action = action;
            this.extra = extra == null ? null : new LinkedHashMap<>(extra);
            this.generation = generation;
            this.instance = instance == null ? "" : instance;
            this.accepted = accepted;
            this.undo = undo;
        }
    }
    /**
     * Runs a view action now, or queues it behind the one in flight. A drop at a place has
     * already moved its node: whenever the action is refused, fails, or is discarded before
     * Go saw it, the node goes back.
     */
    private void viewAction(Frame f, String action, Map<String, String> extra) {
        Object placement = f.viewTree == null ? null : f.viewTree.dispatchedPlacement();
        ViewTree textTree = f.viewTree != null && f.viewTree.dispatchedTextInput() != null
                ? f.viewTree
                : (f.composerHeaderTree != null && f.composerHeaderTree.dispatchedTextInput() != null ? f.composerHeaderTree : null);
        Object sentInput = textTree == null ? null : textTree.dispatchedTextInput();
        Runnable accepted = sentInput == null ? null : () -> textTree.textInputAccepted(sentInput);
        Runnable undo = (placement == null && sentInput == null) ? null : () -> {
            if (placement != null && f.viewTree != null) f.viewTree.placementRejected(placement);
            if (sentInput != null) textTree.textInputRejected(sentInput);
        };
        if (!foreground || destroyed || f != current || f.retired) {
            if (undo != null) undo.run();
            return;
        }
        if (f.busy && f.screen != null && f.screen.has("view") && !f.screen.has("form")
                && !f.uncertain && !navigationPending && presentation == null && !services.busy()) {
            if (f.queuedViewActions.size() < MAX_QUEUED_VIEW_ACTIONS) {
                if (sentInput != null) textTree.textInputQueued(sentInput);
                f.queuedViewActions.addLast(new QueuedViewAction(action, extra, foregroundGeneration, f.instance, accepted, undo));
            } else {
                Log.w("gofastr-native", "Dropped view action " + action + ": action queue full (" + MAX_QUEUED_VIEW_ACTIONS + ")");
                if (undo != null) undo.run();
            }
            return;
        }
        action(f, action, extra, accepted, undo);
    }
    /** Empties the queue; every drop in it that Go never saw is undone. */
    private void discardQueuedViewActions(Frame f) {
        while (!f.queuedViewActions.isEmpty()) {
            QueuedViewAction dropped = f.queuedViewActions.removeFirst();
            if (dropped.undo != null) dropped.undo.run();
        }
    }
    private boolean drainQueuedViewAction(Frame f) {
        if (f.queuedViewActions.isEmpty()) return false;
        if (!foreground || destroyed || f.retired || !f.screen.has("view") || f.screen.has("form") || !canAct(f)) {
            discardQueuedViewActions(f);
            return false;
        }
        QueuedViewAction next = f.queuedViewActions.peekFirst();
        if (next == null || next.generation != foregroundGeneration || !next.instance.equals(f.instance)) {
            discardQueuedViewActions(f);
            return false;
        }
        f.queuedViewActions.removeFirst();
        action(f, next.action, next.extra, next.accepted, next.undo);
        return true;
    }
    private boolean tryRefreshView(Frame f, String route, Map<String, String> query, String instance, long revision, int generation) {
        return tryRefreshView(f, route, query, instance, revision, generation, null);
    }
    /** With a viewport, sends viewport/v1's viewport command, which Go answers like refresh-view. */
    private boolean tryRefreshView(Frame f, String route, Map<String, String> query, String instance, long revision, int generation, JSONObject viewport) {
        boolean viewOnly = f.screen.has("view") && f.viewTree != null
                && !f.screen.has("form") && !f.screen.has("list")
                && !f.screen.has("table") && !f.screen.has("grid")
                && !f.screen.has("richText");
        if (!viewOnly || f.viewRevision == 0) return false;
        long baseRevision = f.viewRevision;
        JSONObject req = JSON.object("kind", viewport == null ? "refresh-view" : "viewport", "connection", connection, "instance", instance,
                "revision", revision, "viewRevision", baseRevision);
        if (viewport != null) put(req, "viewport", viewport);
        shortCall(req, reply -> {
            if (destroyed || generation != privacyGeneration || navigationPending || f != current || f.busy || f.retired
                    || revision != f.revision || !instance.equals(f.instance) || f.viewRevision != baseRevision) {
                return;
            }
            if (!reply.has("error")) {
                long nextRevision = reply.optLong("viewRevision");
                if (reply.has("changed") && !reply.optBoolean("changed", true) && nextRevision == baseRevision) {
                    // Go kept its tree: a node still shown where it was dropped goes back to its place in it.
                    if (f.viewTree != null) f.viewTree.settlePlacement();
                    if (reply.has("dataVersion")) f.dataVersion = reply.optString("dataVersion");
                    stopWatch();
                    if (foreground && !f.busy) watch(f);
                    return;
                }
                JSONObject patch = reply.optJSONObject("viewPatch");
                if (patch != null && patch.optLong("baseRevision") == baseRevision && nextRevision > baseRevision && f.viewTree != null) {
                    if (reply.optBoolean("componentsUpdated", false)) {
                        JSONArray nextComps = reply.optJSONArray("components");
                        put(f.screen, "components", nextComps != null ? nextComps : new JSONArray());
                        f.reconcileComponents();
                    }
                    Frame.ReadingPlace readingPlace = f.captureReadingPlace();
                    if (f.viewTree.applyPatch(patch)) {
                        f.viewRevision = nextRevision;
                        JSONObject patchedTree = f.viewTree.currentTree();
                        if (patchedTree != null) put(f.screen, "view", patchedTree);
                        if (f.shouldAutoScrollOnRefresh(f.screen.optJSONObject("composer"))) f.scrollContentToBottom();
                        f.settleReadingPlace(readingPlace);
                        if (reply.has("dataVersion")) f.dataVersion = reply.optString("dataVersion");
                        stopWatch();
                        if (foreground && !f.busy) watch(f);
                        return;
                    }
                }
                JSONObject updated = reply.optJSONObject("screen");
                if (updated != null && !updated.has("form") && updated.has("protection") == f.screen.has("protection")) {
                    f.screen = updated;
                    f.viewRevision = nextRevision;
                    f.values = JSON.values(updated.optJSONObject("values"));
                    JSONObject live = updated.optJSONObject("live");
                    f.dataVersion = live == null ? "" : reply.optString("dataVersion", live.optString("version"));
                    f.update();
                    toolbar();
                    stopWatch();
                    if (foreground && !f.busy) watch(f);
                    return;
                }
            }
            JSONObject refreshError = reply.optJSONObject("error");
            if (refreshError != null && "pending".equals(refreshError.optString("code"))) {
                if (foreground) watch(f);
                return;
            }
            open(route, query, "refresh", f);
        });
        return true;
    }
    private void failure(String message,Exception e) { if(e!=null)Log.e("gofastr-native",message,e); if(destroyed)return; if(current!=null)current.status(message); else { viewport.removeAllViews(); viewport.addView(text(message,18)); } }
    static void put(JSONObject object,String key,Object value) { try { object.put(key,value); }catch(Exception e){throw new IllegalArgumentException(e);} }

    static boolean isSafeComponentToken(String token) {
        if (token == null || token.isEmpty() || token.length() > 128 || ".".equals(token) || "..".equals(token)) return false;
        for (int i = 0; i < token.length(); i++) {
            char c = token.charAt(i);
            if ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == ':') continue;
            return false;
        }
        return true;
    }
    static String componentEventTarget(JSONObject map, String key) {
        if (map == null || key == null || key.isEmpty()) return "";
        Object value = map.opt(key);
        return value instanceof String ? (String) value : "";
    }
    static String componentActionTarget(JSONObject actions, String key) {
        if (!isSafeComponentToken(key)) return "";
        String target = componentEventTarget(actions, key);
        return isSafeComponentToken(target) ? target : "";
    }
    static String componentDestinationTarget(JSONObject destinations, String key) {
        if (!isSafeComponentToken(key)) return "";
        return componentEventTarget(destinations, key);
    }

    static String composerValueKey(JSONObject composer) {
        String key = composer == null ? "" : composer.optString("valueKey", "");
        return key.isEmpty() ? "body" : key;
    }
    static String composerSendLabel(JSONObject composer) {
        String label = composer == null ? "" : composer.optString("sendLabel", "").trim();
        return label.isEmpty() ? "Send" : label;
    }
    static int composerMaxLength(JSONObject composer) {
        int max = composer == null ? 0 : composer.optInt("maxLength", 0);
        return max <= 0 ? 2000 : Math.min(max, 8192);
    }
    static boolean composerAllowsTextChange(String before, String after, int maxLength) {
        int length = after.codePointCount(0, after.length());
        return length <= maxLength || length < before.codePointCount(0, before.length());
    }
    static String composerInputDescription(JSONObject composer) {
        String placeholder = composer == null ? "" : composer.optString("placeholder", "");
        return placeholder.isEmpty() ? "Message" : placeholder;
    }
    static boolean composerIsMultiline(JSONObject composer) {
        return composer != null && composer.optBoolean("multiline", false);
    }
    static boolean composerUsesCardLayout(JSONObject composer) {
        if (composer == null) return false;
        if (composer.optBoolean("multiline", false)) return true;
        if (composer.optJSONObject("header") != null) return true;
        JSONArray leading = composer.optJSONArray("leadingActions");
        JSONArray trailing = composer.optJSONArray("trailingActions");
        return (leading != null && leading.length() > 0) || (trailing != null && trailing.length() > 0);
    }
    static final class ComposerTriggerMatch {
        final JSONObject trigger;
        final String prefix;
        final String query;
        final int start;
        final int end;
        ComposerTriggerMatch(JSONObject trigger, String prefix, String query, int start, int end) {
            this.trigger = trigger;
            this.prefix = prefix;
            this.query = query;
            this.start = start;
            this.end = end;
        }
    }
    static String composerTriggerPresentation(JSONObject trigger) {
        if (trigger == null) return "popover";
        String p = trigger.optString("presentation", "");
        return p.isEmpty() ? "popover" : p;
    }
    private static boolean composerIsWhitespace(char c) {
        return c == ' ' || c == '\t' || c == '\n' || c == '\r';
    }
    private static boolean composerRangeOverlapsTokens(int start, int end, List<int[]> tokenBounds) {
        if (tokenBounds == null) return false;
        for (int[] b : tokenBounds) {
            if (b != null && b.length >= 2 && start < b[1] && end > b[0]) return true;
        }
        return false;
    }
    static ComposerTriggerMatch composerDetectTrigger(JSONObject composer, String text, int cursor) {
        return composerDetectTrigger(composer, text, cursor, null);
    }
    static ComposerTriggerMatch composerDetectTrigger(JSONObject composer, String text, int cursor, List<int[]> tokenBounds) {
        if (composer == null || text == null) return null;
        JSONArray triggers = composer.optJSONArray("triggers");
        if (triggers == null || triggers.length() == 0) return null;
        int cur = Math.max(0, Math.min(cursor, text.length()));
        int lineStart = cur;
        while (lineStart > 0) {
            char c = text.charAt(lineStart - 1);
            if (c == '\n' || c == '\r') break;
            lineStart--;
        }
        int wordStart = cur;
        while (wordStart > lineStart && !composerIsWhitespace(text.charAt(wordStart - 1))) {
            wordStart--;
        }
        ComposerTriggerMatch best = null;
        for (int i = 0; i < triggers.length(); i++) {
            JSONObject trig = triggers.optJSONObject(i);
            if (trig == null) continue;
            String prefix = trig.optString("prefix", "");
            if (prefix.isEmpty()) continue;
            ComposerTriggerMatch candidate = null;
            if ("[[".equals(prefix)) {
                int idx = text.lastIndexOf("[[", cur - 1);
                if (idx >= lineStart) {
                    int after = idx + 2;
                    if (after <= cur) {
                        String query = text.substring(after, cur);
                        boolean boundaryOk = idx == lineStart || composerIsWhitespace(text.charAt(idx - 1));
                        if (boundaryOk && !query.contains("]]") && !composerRangeOverlapsTokens(idx, cur, tokenBounds)) {
                            candidate = new ComposerTriggerMatch(trig, prefix, query, idx, cur);
                        }
                    }
                }
            } else {
                if (wordStart + prefix.length() <= cur && text.startsWith(prefix, wordStart)) {
                    if (!composerRangeOverlapsTokens(wordStart, cur, tokenBounds)) {
                        String query = text.substring(wordStart + prefix.length(), cur);
                        candidate = new ComposerTriggerMatch(trig, prefix, query, wordStart, cur);
                    }
                }
            }
            if (candidate != null) {
                if (best == null || candidate.start > best.start
                        || (candidate.start == best.start && candidate.prefix.length() > best.prefix.length())) {
                    best = candidate;
                }
            }
        }
        return best;
    }
    static List<JSONObject> composerFilterTriggerItems(JSONObject trigger, String query) {
        List<JSONObject> prefixMatches = new ArrayList<>();
        List<JSONObject> otherMatches = new ArrayList<>();
        if (trigger == null) return prefixMatches;
        JSONArray items = trigger.optJSONArray("items");
        if (items == null) return prefixMatches;
        String q = query == null ? "" : query.trim().toLowerCase(Locale.ROOT);
        for (int i = 0; i < items.length(); i++) {
            JSONObject item = items.optJSONObject(i);
            if (item == null) continue;
            if (q.isEmpty()) {
                prefixMatches.add(item);
                continue;
            }
            String label = item.optString("label", "").toLowerCase(Locale.ROOT);
            if (label.startsWith(q)) {
                prefixMatches.add(item);
                continue;
            }
            String sub = item.optString("subtitle", "").toLowerCase(Locale.ROOT);
            String badge = item.optString("badge", "").toLowerCase(Locale.ROOT);
            String kw = item.optString("keywords", "").toLowerCase(Locale.ROOT);
            if (label.contains(q) || sub.contains(q) || badge.contains(q) || kw.contains(q)) {
                otherMatches.add(item);
            }
        }
        prefixMatches.addAll(otherMatches);
        return prefixMatches;
    }
    static Map<String, String> composerTriggerItemActionValues(String prefix, JSONObject item) {
        Map<String, String> out = new LinkedHashMap<>();
        if (item != null) {
            JSONObject vals = item.optJSONObject("values");
            if (vals != null) {
                Iterator<String> keys = vals.keys();
                while (keys.hasNext()) {
                    String k = keys.next();
                    String v = vals.optString(k, "");
                    out.put(k, v);
                }
            }
            out.put("itemId", item.optString("id", ""));
        }
        out.put("trigger", prefix == null ? "" : prefix);
        return out;
    }
    static Map<String, String> composerTriggerQueryValues(String prefix, String query) {
        Map<String, String> out = new LinkedHashMap<>();
        out.put("trigger", prefix == null ? "" : prefix);
        out.put("query", query == null ? "" : query);
        return out;
    }
    static String composerSerializeTokenizedText(String displayText, List<int[]> tokenBounds, List<String> tokenWireValues) {
        if (displayText == null) return "";
        if (tokenBounds == null || tokenWireValues == null || tokenBounds.isEmpty()) return displayText;
        int n = Math.min(tokenBounds.size(), tokenWireValues.size());
        Integer[] order = new Integer[n];
        for (int i = 0; i < n; i++) order[i] = i;
        Arrays.sort(order, (a, b) -> Integer.compare(tokenBounds.get(a)[0], tokenBounds.get(b)[0]));
        StringBuilder sb = new StringBuilder();
        int pos = 0;
        for (int idx : order) {
            int[] bounds = tokenBounds.get(idx);
            if (bounds == null || bounds.length < 2) continue;
            int s = Math.max(pos, Math.min(bounds[0], displayText.length()));
            int e = Math.max(s, Math.min(bounds[1], displayText.length()));
            if (s > pos) sb.append(displayText, pos, s);
            String wire = tokenWireValues.get(idx);
            if (wire != null) sb.append(wire);
            pos = e;
        }
        if (pos < displayText.length()) sb.append(displayText, pos, displayText.length());
        return sb.toString();
    }
    static String composerAccessoryIconName(String icon) {
        if (icon == null || icon.isEmpty()) return "";
        switch (icon) {
            case "file": return "paperclip";
            case "audio": return "mic";
            default: return icon;
        }
    }
    static boolean composerEditorActionSubmits(int actionId, int sendActionId, boolean enterKeyDown) {
        return actionId == sendActionId || enterKeyDown;
    }
    static boolean composerEditorActionSubmits(int actionId, int sendActionId, boolean enterKeyDown, boolean multiline) {
        if (multiline) return false;
        return composerEditorActionSubmits(actionId, sendActionId, enterKeyDown);
    }
    static boolean composerActionCanRun(JSONObject composer, JSONObject action, boolean canAct, boolean sending) {
        return composer != null
                && !composer.optBoolean("disabled", false)
                && action != null
                && !action.optBoolean("disabled", false)
                && !action.optString("id", "").isEmpty()
                && canAct
                && !sending;
    }
    // A rejected handler can also return a response. Explicit commit receipts
    // survive a later failure to store the draft or navigate.
    static boolean composerSettledAccepted(JSONObject settled) {
        return settled != null && (Boolean.TRUE.equals(settled.opt("committed"))
                || (settled.has("response") && settled.optJSONObject("error") == null));
    }
    static String composerTrimmedPayload(String raw) {
        return raw == null ? "" : raw.trim();
    }
    static boolean composerCanSubmit(JSONObject composer, String raw, boolean canAct, boolean sending) {
        String text = composerTrimmedPayload(raw);
        return composer != null
                && !composer.optBoolean("disabled", false)
                && !composer.optString("action", "").isEmpty()
                && canAct
                && !sending
                && (composer.optBoolean("allowEmpty", false) || !text.isEmpty())
                && text.codePointCount(0, text.length()) <= composerMaxLength(composer);
    }
    static String composerEditID(JSONObject composer) {
        JSONObject edit = composer == null ? null : composer.optJSONObject("edit");
        return edit == null ? "" : edit.optString("id", "");
    }
    /** What a new screen does to the text: "keep", "begin" an edit or "restore" the draft. */
    static String composerEditStep(String wanted, String active, String ended) {
        if (wanted.isEmpty()) return active.isEmpty() ? "keep" : "restore";
        return wanted.equals(active) || wanted.equals(ended) ? "keep" : "begin";
    }
    static boolean composerSendScrolls(String sentEdit, JSONObject composer) {
        return sentEdit.isEmpty() && composer != null && composer.optBoolean("autoScroll", false);
    }
    /** What a confirmed send does: "clear" the draft, "restore" it, "drop" the one set aside, or "keep". */
    static String composerSentStep(String sent, String active) {
        if (sent.isEmpty()) return active.isEmpty() ? "clear" : "drop";
        return sent.equals(active) ? "restore" : "keep";
    }
    /** The input as ComposerEditState sees it. draft returns a copy that keeps its spans. */
    interface ComposerField {
        CharSequence draft();
        void show(CharSequence text);
        void clear();
    }
    /** Puts the errors of a refused action at their fields, in the order of the form. */
    static final class FieldErrors {
        interface Field {
            String label();
            void setError(String message);
            void open();
            void reveal();
        }
        private final Map<String, Field> fields = new LinkedHashMap<>();
        private String status = "", spoken = "";
        void put(String key, Field field) { fields.put(key, field); }
        void clear() { fields.clear(); }
        boolean isEmpty() { return fields.isEmpty(); }
        void clear(String key) {
            Field field = fields.get(key);
            if (field != null) field.setError("");
        }
        /** Marks every field, opens what hides one and scrolls to the first. */
        void show(String message, Map<String, String> errors) {
            Field first = null;
            StringBuilder lines = new StringBuilder();
            for (Map.Entry<String, Field> entry : fields.entrySet()) {
                Field field = entry.getValue();
                String error = errors.getOrDefault(entry.getKey(), "");
                field.setError(error);
                if (error.isEmpty()) continue;
                if (first == null) first = field;
                field.open();
                if (!error.equals(message)) lines.append(lines.length() == 0 ? "" : "\n").append(field.label()).append(": ").append(error);
            }
            spoken = lines.toString();
            StringBuilder rest = new StringBuilder(message);
            for (Map.Entry<String, String> entry : errors.entrySet()) {
                String error = entry.getValue();
                if (!fields.containsKey(entry.getKey()) && !error.isEmpty() && !error.equals(message)) rest.append('\n').append(error);
            }
            status = rest.toString();
            if (first != null) first.reveal();
        }
        /** The message and the errors of fields that are not on the screen. */
        String status() { return status; }
        /** The errors the status line leaves out, with their labels. */
        String spoken() { return spoken; }
    }

    /** The details and the filters, which hide their fields until they open. */
    static final class FieldPanels {
        interface Panel {
            boolean holds(Object field);
            boolean isOpen();
            void toggle();
        }
        private final List<Panel> panels = new ArrayList<>();
        void add(Panel panel) { panels.add(panel); }
        void clear() { panels.clear(); }
        /** Opens what hides a field. A panel that is open stays open. */
        void open(Object field) {
            for (Panel panel : panels) if (panel.holds(field) && !panel.isOpen()) panel.toggle();
        }
    }

    /** Which edit a composer shows, and the unsent draft that comes back after it. */
    static final class ComposerEditState {
        private String editing = "", ended = "";
        private CharSequence aside;
        /** The ID a send carries, empty for a new message. */
        String editing() { return editing; }
        boolean hasEdit() { return !editing.isEmpty() || aside != null; }
        /** Follows the edit of a new screen. True when the field has to show its content. */
        boolean follow(String wanted, ComposerField field) {
            String step = composerEditStep(wanted, editing, ended);
            if (!wanted.equals(ended)) ended = "";
            if (field == null || step.equals("keep")) return false;
            if (step.equals("restore")) {
                restore(field);
                return false;
            }
            if (editing.isEmpty()) aside = field.draft();
            editing = wanted;
            return true;
        }
        /** Settles a confirmed send, where sent is what editing returned at Send. */
        void sent(String sent, ComposerField field) {
            switch (composerSentStep(sent, editing)) {
                case "clear": field.clear(); break;
                case "drop": aside = null; break;
                case "restore": ended = sent; restore(field); break;
                default: break;
            }
        }
        void reset() {
            editing = ended = "";
            aside = null;
        }
        private void restore(ComposerField field) {
            CharSequence draft = aside == null ? "" : aside;
            editing = "";
            aside = null;
            field.show(draft);
        }
    }
    static Map<String, String> composerActionValues(JSONObject composer, String raw, String editID) {
        Map<String, String> values = new LinkedHashMap<>();
        values.put(composerValueKey(composer), composerTrimmedPayload(raw));
        values.put("_gfw_composer_edit", editID);
        return values;
    }
    static int composerPinnedScrollY(int contentBottom, int scrollHeight, int paddingBottom) {
        return Math.max(0, contentBottom - scrollHeight + paddingBottom);
    }
    static boolean composerIsNearBottom(int contentBottom, int scrollHeight, int paddingBottom, int scrollY, int thresholdPx) {
        int maxY = composerPinnedScrollY(contentBottom, scrollHeight, paddingBottom);
        return (maxY - scrollY) <= thresholdPx;
    }
    static boolean composerShouldPinOnViewportShrink(
            JSONObject composer,
            int contentBottom,
            int oldScrollHeight,
            int newScrollHeight,
            int paddingBottom,
            int oldScrollY,
            int thresholdPx) {
        if (composer == null || newScrollHeight <= 0 || newScrollHeight >= oldScrollHeight) return false;
        return composerIsNearBottom(contentBottom, oldScrollHeight, paddingBottom, oldScrollY, thresholdPx);
    }
    static final long COMPOSER_SETTLE_MS = 1500;
    static boolean composerPrefersInnerScroll(int innerContent, int innerHeight, int outerContent, int outerHeight) {
        if (innerContent > innerHeight) return true;
        return outerContent <= outerHeight;
    }
    static boolean composerHoldsBottom(long now, long settleUntil, int scrollY, int pinnedY, int slopPx) {
        return now <= settleUntil && Math.abs(scrollY - pinnedY) <= slopPx;
    }
    static boolean composerShouldAutoScrollOnRefresh(JSONObject composer, boolean didInitialAutoScroll, boolean pendingSendScroll, boolean nearBottom) {
        if (composer == null || !composer.optBoolean("autoScroll", false)) return false;
        if (pendingSendScroll || !didInitialAutoScroll) return true;
        return nearBottom;
    }

    final class Frame {
        String instance="",dataVersion=""; JSONObject screen,editor,lastError,deferredResponse,deferredReply;
        ActionOpen actionOpen;
        Submission continuation;
        Map<String,String> values=new LinkedHashMap<>(); long revision, viewRevision; int scrollY;
        String lastHandoff = "", lastAudioRoute = "";
        final List<Submission> savedActions = new ArrayList<>();
        boolean busy,settling,checkpointDeferred,uncertain,watching,recovered,recoveringSavedActions,updating,modal,selectionMode,retired;
        Dialog routeDialog,comboboxDialog,composerTriggerDialog;LinearLayout modalBody,modalBar;FrameLayout modalViewport;
        ScrollView scroll, composerScrollObserved; FrameLayout fullBleedHost; LinearLayout composerHost,composerBar,composerCard,composerHeaderContainer,composerTriggerTray,composerTriggerList,composerAccessoryRow,composerLeadingRow,composerTrailingRow,content,rows,media,componentGroup,detailsPanel; View composerDivider; TextView status,richTextView,composerTriggerHeader; EditText composerInput; Button detailsToggle,composerSend;
        ViewTree composerHeaderTree;
        ComposerTriggerMatch composerActiveTrigger;
        String composerDismissedTriggerKey = "", composerLastActionTriggerKey = "", composerLastQueryKey = "";
        Runnable composerTriggerQueryTask, composerTriggerSheetRefresh;
        boolean composerUpdatingInput;
        long composerRevision, composerGeneration;
        String composerKey = "";
        View.OnLayoutChangeListener composerScrollLayoutListener;
        ScrollView composerSettlePinned;
        View.OnLayoutChangeListener composerSettleListener;
        final List<View> composerSettleViews = new ArrayList<>();
        long composerSettleUntil;
        int composerSettleY;
        final List<JSONObject> composerActionModels = new ArrayList<>();
        final List<View> composerActionViews = new ArrayList<>();
        String composerActionsSignature = "";
        final ComposerEditState composerEdits = new ComposerEditState();
        final ComposerField composerField = new ComposerField() {
            @Override public CharSequence draft() {
                Editable draft = composerInput.getText();
                return draft == null ? null : new android.text.SpannableStringBuilder(draft);
            }
            @Override public void show(CharSequence text) { setComposerText(text); }
            @Override public void clear() { setComposerText(""); }
        };
        boolean composerSending, didInitialAutoScroll, composerAutoScrollPending, composerCardMode, composerMultilineMode;
        View displayRoot() {
            if (composerHost != null) return composerHost;
            if (virtualListHost != null) return virtualListHost;
            return fullBleedHost != null ? fullBleedHost : scroll;
        }
        final RichText richText=new RichText();
        ViewTree viewTree;
        final ArrayDeque<QueuedViewAction> queuedViewActions = new ArrayDeque<>();
        final Map<String,View> controls=new LinkedHashMap<>();
        final Map<String,JSONObject> fieldDefs=new LinkedHashMap<>();
        final Map<String,FormControls.FieldControl> fieldControls=new LinkedHashMap<>();
        final FieldErrors fieldErrors=new FieldErrors();
        final FieldPanels panels=new FieldPanels();
        final Map<String,FormControls.SecureTextControl> secureControls=new LinkedHashMap<>();
        final List<FormControls.SliderControl> sliderControls=new ArrayList<>();
        final Map<String,String> secureValues=new LinkedHashMap<>();
        final Map<String,Long> secureRevisions=new LinkedHashMap<>();
        long secureRevision;
        FormControls.ProgressControl progressControl;
        final Map<String,ComponentSlot> components=new LinkedHashMap<>();
        final SectionedLists listRenderer=new SectionedLists();
        LinearLayout virtualListHost, virtualListTop, virtualFooterBox;
        ListView virtualListView;
        TextView virtualListHeader;
        VirtualListAdapter virtualListAdapter;
        MediaContent legacy;
        Tables tableView;
        VideoPlayer video;
        boolean pipIsolated;
        int pipSavedScrollY;
        int pipContentPadLeft, pipContentPadTop, pipContentPadRight, pipContentPadBottom;
        ViewGroup.LayoutParams pipContentLayoutParams, pipMediaLayoutParams, pipVideoLayoutParams;
        final IdentityHashMap<View, Integer> pipHiddenViews = new IdentityHashMap<>();
        SwipeRow revealedRow;
        final Grids.State gridState=new Grids.State();
        View retainedFocus;String retainedFocusTag="";int caretStart,caretEnd;boolean retainedKeyboard;
        final Runnable checkpointTask=()->checkpoint(this,null);
        Runnable searchTask;
        void rememberFocus(){View root=displayRoot();retainedFocus=root!=null?root.findFocus():null;retainedFocusTag=retainedFocus!=null && retainedFocus.getTag() instanceof String?(String)retainedFocus.getTag():"";android.graphics.Rect visible=new android.graphics.Rect();View anchor=root!=null?root:scroll;if(anchor!=null){anchor.getWindowVisibleDisplayFrame(visible);retainedKeyboard=anchor.getRootView().getHeight()-visible.bottom>dp(180);}else{retainedKeyboard=false;}if(retainedFocus instanceof EditText){caretStart=((EditText)retainedFocus).getSelectionStart();caretEnd=((EditText)retainedFocus).getSelectionEnd();}}
        void restoreFocus(){if(retainedFocus!=null && retainedFocus.isAttachedToWindow() && retainedFocus.isEnabled()){retainedFocus.requestFocus();if(retainedFocus instanceof EditText){EditText input=(EditText)retainedFocus;int size=input.length();input.setSelection(Math.max(0,Math.min(caretStart,size)),Math.max(0,Math.min(caretEnd,size)));if(retainedKeyboard)((android.view.inputmethod.InputMethodManager)getSystemService(INPUT_METHOD_SERVICE)).showSoftInput(input,android.view.inputmethod.InputMethodManager.SHOW_IMPLICIT);}return;}if(!retainedFocusTag.isEmpty())gridState.restoreFocus(retainedFocusTag);}
        boolean hasViewUnsentInput() {
            return (viewTree != null && viewTree.hasUnsentInput())
                    || (composerHeaderTree != null && composerHeaderTree.hasUnsentInput());
        }
        void status(String message) {
            if (COMPOSER_CHANGED.equals(message) && fullBleedHost != null && this == current && foreground) {
                Toast.makeText(GofastrActivity.this, message, Toast.LENGTH_LONG).show();
            }
            if (status != null) {
                status.setText(message);
                int next = message.isEmpty() ? View.GONE : View.VISIBLE;
                if (pipIsolated) {
                    pipHiddenViews.put(status, next);
                    status.setVisibility(View.GONE);
                } else {
                    status.setVisibility(next);
                }
            }
        }
        void enterPictureInPictureLayout(VideoPlayer player) {
            if (player == null || content == null || media == null) return;
            if (!pipIsolated) {
                pipIsolated = true;
                pipSavedScrollY = scroll != null ? scroll.getScrollY() : 0;
                pipContentPadLeft = content.getPaddingLeft();
                pipContentPadTop = content.getPaddingTop();
                pipContentPadRight = content.getPaddingRight();
                pipContentPadBottom = content.getPaddingBottom();
                pipContentLayoutParams = content.getLayoutParams();
                pipMediaLayoutParams = media.getLayoutParams();
                pipVideoLayoutParams = player.view().getLayoutParams();
            }
            applyPictureInPictureIsolation(player);
        }
        void applyPictureInPictureIsolation(VideoPlayer player) {
            if (player == null || content == null || media == null) return;
            content.setPadding(0, 0, 0, 0);
            content.setLayoutParams(new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
            for (int i = 0; i < content.getChildCount(); i++) {
                View child = content.getChildAt(i);
                if (child == media) continue;
                if (!pipHiddenViews.containsKey(child)) {
                    pipHiddenViews.put(child, child.getVisibility());
                }
                child.setVisibility(View.GONE);
            }
            media.setVisibility(View.VISIBLE);
            media.setLayoutParams(new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
            View videoView = player.view();
            for (int i = 0; i < media.getChildCount(); i++) {
                View child = media.getChildAt(i);
                if (child == videoView) continue;
                if (!pipHiddenViews.containsKey(child)) {
                    pipHiddenViews.put(child, child.getVisibility());
                }
                child.setVisibility(View.GONE);
            }
            videoView.setVisibility(View.VISIBLE);
            videoView.setLayoutParams(new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
            if (scroll != null) {
                scroll.scrollTo(0, 0);
            }
        }
        void restorePictureInPictureHiddenViews() {
            for (Map.Entry<View, Integer> entry : pipHiddenViews.entrySet()) {
                entry.getKey().setVisibility(entry.getValue());
            }
            pipHiddenViews.clear();
        }
        void exitPictureInPictureLayout(VideoPlayer player) {
            if (!pipIsolated) return;
            pipIsolated = false;
            restorePictureInPictureHiddenViews();
            if (content != null) {
                content.setPadding(pipContentPadLeft, pipContentPadTop, pipContentPadRight, pipContentPadBottom);
                content.setLayoutParams(pipContentLayoutParams != null
                        ? pipContentLayoutParams
                        : new FrameLayout.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            }
            if (media != null) {
                media.setLayoutParams(pipMediaLayoutParams != null
                        ? pipMediaLayoutParams
                        : new LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            }
            VideoPlayer target = video != null ? video : player;
            if (target != null) {
                target.view().setLayoutParams(pipVideoLayoutParams != null
                        ? pipVideoLayoutParams
                        : new LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            }
            pipContentLayoutParams = null;
            pipMediaLayoutParams = null;
            pipVideoLayoutParams = null;
            int restoreScrollY = pipSavedScrollY;
            pipSavedScrollY = 0;
            if (scroll != null) {
                scroll.scrollTo(0, restoreScrollY);
                scroll.post(() -> {
                    if (!pipIsolated && this == current && !retired && scroll != null) {
                        scroll.scrollTo(0, restoreScrollY);
                    }
                });
            }
        }
        void syncPictureInPictureLayout() {
            if (video != null && video == pipOwner && !isFrameVideoEligibleForPictureInPicture(this, video)) {
                clearVideoPictureInPictureOwner(video);
                return;
            }
            if (pipIsolated) {
                if (this == current && video != null && video == pipOwner
                        && isActivityInPictureInPictureMode()
                        && isFrameVideoEligibleForPictureInPicture(this, video)) {
                    applyPictureInPictureIsolation(video);
                } else {
                    exitPictureInPictureLayout(video);
                }
            }
        }
        void build() {
            JSONObject previousTheme = buildingTheme;
            buildingTheme = screen == null ? null : screen.optJSONObject("theme");
            try {
            panels.clear();
            scroll=ViewTree.newScreenScrollView(GofastrActivity.this); scroll.setFillViewport(true); identify(scroll,"native.screen");
            content=column();content.setPadding(dp(20),dp(12),dp(20),dp(28)); scroll.addView(content);
            if(screen.optBoolean("largeTitle")){TextView heading=text(screen.optString("title"),34);appearance.typography(heading,Appearance.Tone.HEADING);heading.setPadding(0,0,0,dp(4));if(android.os.Build.VERSION.SDK_INT>=28)heading.setAccessibilityHeading(true);content.addView(heading);}
            if(!screen.optString("prompt").isEmpty()){TextView prompt=text(screen.optString("prompt"),14);appearance.typography(prompt,Appearance.Tone.SECONDARY);prompt.setPadding(0,0,0,dp(20));content.addView(prompt);}
            status=text("",13);appearance.typography(status,Appearance.Tone.SECONDARY);identify(status,"native.status");status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);content.addView(status);status("");
            progressControl=new FormControls.ProgressControl(GofastrActivity.this,formStylist);
            LinearLayout.LayoutParams progressLayout=new LinearLayout.LayoutParams(-1,-2);
            progressLayout.bottomMargin=dp(16);
            content.addView(progressControl.view(),progressLayout);
            JSONObject form=screen.optJSONObject("form"),list=screen.optJSONObject("list");
            boolean componentsFirst=form!=null && form.optBoolean("componentsFirst",false);
            componentGroup=column();
            if(componentsFirst)content.addView(componentGroup);
            if(form!=null) {
                status(form.optString("status"));
                JSONArray fields=JSON.array(form,"fields");
                LinearLayout details=column();details.setPadding(dp(16),dp(8),dp(16),dp(16));appearance.apply(details,Appearance.Tone.SURFACE);
                for(int i=0;i<fields.length();i++){JSONObject field=fields.optJSONObject(i); addField(field,field.optString("style").equals("detail")?details:content,false);}
                if(details.getChildCount()>0) {
                    String detailsTitle=form.optString("detailsTitle","Details");
                    detailsToggle=button(detailsTitle,"native.details",v->{details.setVisibility(details.getVisibility()==View.VISIBLE?View.GONE:View.VISIBLE);disclosure(detailsToggle,detailsTitle,details.getVisibility()==View.VISIBLE);});
                    appearance.apply(detailsToggle,Appearance.Tone.OUTLINE);detailsToggle.setGravity(Gravity.START|Gravity.CENTER_VERTICAL);disclosure(detailsToggle,detailsTitle,false);detailsPanel=details;addPanel(details,detailsToggle);details.setVisibility(View.GONE);
                }
            }
            if(list!=null) {
                String search=list.optString("searchKey");
                if(!search.isEmpty()) {
                    EditText input=new EditText(GofastrActivity.this);input.setSingleLine(true);input.setTextSize(16);input.setHint(list.optString("searchPlaceholder","Search"));input.setText(values.getOrDefault(search,""));input.setContentDescription(list.optString("searchPlaceholder","Search"));identify(input,"native.search");
                    appearance.apply(input,Appearance.Tone.SEARCH);input.setPadding(dp(16),dp(14),dp(16),dp(14));input.setCompoundDrawables(appearance.icon("search",muted(),20),null,null,null);input.setCompoundDrawablePadding(dp(10));
                    controls.put(search,input);content.addView(input,new LinearLayout.LayoutParams(-1,-2));
                    input.addTextChangedListener(watcher(value->{ if(updating)return;values.put(search,value);revision++;scheduleRefresh(); }));
                }
                JSONArray filters=JSON.array(list,"filters");LinearLayout filterControls=column();for(int i=0;i<filters.length();i++)addField(filters.optJSONObject(i),filterControls,true);
                LinearLayout tools=row();tools.setPadding(0,dp(8),0,dp(8));
                if(filters.length()>0){Button filtersButton=button("Filters","native.filters",v->{filterControls.setVisibility(filterControls.getVisibility()==View.VISIBLE?View.GONE:View.VISIBLE);disclosure((Button)v,"Filters",filterControls.getVisibility()==View.VISIBLE);});disclosure(filtersButton,"Filters",false);addPanel(filterControls,filtersButton);tools.addView(filtersButton);}
                tools.addView(new View(GofastrActivity.this),new LinearLayout.LayoutParams(0,1,1));
                if(list.has("selection"))tools.addView(button("Select","native.select",v->{if(!interactionsAllowed(this))return;selectionMode=!selectionMode;((Button)v).setText(selectionMode?"Done":"Select");if(!selectionMode){values.put(list.optJSONObject("selection").optString("key"),"[]");revision++;}update();}));
                if(list.optBoolean("refreshable"))tools.addView(button("Refresh","native.refresh",v->{recovered=false;refresh(this);}));content.addView(tools);
                filterControls.setPadding(dp(16),dp(8),dp(16),dp(12));appearance.apply(filterControls,Appearance.Tone.SURFACE);filterControls.setVisibility(View.GONE);content.addView(filterControls);
            }
            rows=column();content.addView(rows); media=column();content.addView(media); if(!componentsFirst)content.addView(componentGroup);if(detailsPanel!=null){LinearLayout.LayoutParams layout=new LinearLayout.LayoutParams(-1,-2);layout.topMargin=dp(20);content.addView(detailsToggle,layout);content.addView(detailsPanel);}update();
            } finally {
                buildingTheme = previousTheme;
            }
        }
        void scheduleRefresh() {
            if(searchTask!=null)main.removeCallbacks(searchTask);
            searchTask=()->refresh(this);main.postDelayed(searchTask,300);
        }
        void changed(String key,String value,boolean filter) {
            if(updating || value.equals(values.get(key)))return; values.put(key,value);revision++;
            fieldErrors.clear(key);
            if(filter)scheduleRefresh();else { main.removeCallbacks(checkpointTask);main.postDelayed(checkpointTask,350); status(screen.optJSONObject("form").optJSONObject("draft")==null?"":screen.optJSONObject("form").optJSONObject("draft").optString("changed")); }
            inputEdited();
        }
        void secureChanged(String key,String value) {
            if(updating)return;
            String previous=secureValues.getOrDefault(key,"");
            if(value.equals(previous))return;
            secureRevision++;
            if(value.isEmpty()) secureValues.remove(key);
            else secureValues.put(key,value);
            secureRevisions.put(key,secureRevision);
            inputEdited();
        }
        boolean composerChanged() {
            if (composerUpdatingInput || retired || destroyed) return false;
            composerRevision++;
            inputEdited();
            return true;
        }
        void inputEdited() {
            // A new submission need not wait for an obsolete read to return.
            if (this == current && actionOpen != null && actionOpen.superseded()) cancelAskedOpen();
            if (savedActions.removeIf(saved -> saved.inputChanged(this))) toolbar();
        }
        boolean alreadySaved(String action, Map<String,String> extra) {
            if (savedActions.isEmpty()) return false;
            String edit = extra == null ? null : extra.get("_gfw_composer_edit");
            byte[] parameters = Submission.parameters(extra);
            for (Submission saved : savedActions) {
                if (saved.action.equals(action) && !saved.inputChanged(this) && Objects.equals(saved.composerEdit, edit)
                        && Arrays.equals(saved.parameters, parameters)) return true;
            }
            return false;
        }
        Map<String,Long> attachSecureValues(JSONObject target) {
            if(secureControls.isEmpty() || target==null) return Collections.emptyMap();
            Map<String,Long> sent=new LinkedHashMap<>();
            for(Map.Entry<String,FormControls.SecureTextControl> entry:secureControls.entrySet()) {
                FormControls.SecureTextControl control=entry.getValue();
                if(control.disabled || control.readOnly) continue;
                String key=entry.getKey();
                String value=secureValues.get(key);
                if(value!=null && !value.isEmpty()) {
                    put(target,key,value);
                    sent.put(key,secureRevisions.getOrDefault(key,0L));
                }
            }
            return sent;
        }
        void clearSubmittedSecure(Map<String,Long> sent) {
            if(sent==null || sent.isEmpty()) return;
            updating=true;
            for(Map.Entry<String,Long> entry:sent.entrySet()) {
                String key=entry.getKey();
                if(Objects.equals(secureRevisions.get(key),entry.getValue())) {
                    secureValues.remove(key);
                    secureRevisions.remove(key);
                    FormControls.SecureTextControl control=secureControls.get(key);
                    if(control!=null) control.clear();
                }
            }
            updating=false;
        }
        void syncSliderInteractivity() {
            boolean interactive=this==current && !busy && !uncertain && !retired && presentation==null && !services.busy();
            for(FormControls.SliderControl slider:sliderControls) slider.setInteractive(interactive);
        }
        void showFieldErrors(String message,JSONObject errors) {
            Map<String,String> texts=new LinkedHashMap<>();
            for(Iterator<String> keys=errors.keys();keys.hasNext();){String key=keys.next();texts.put(key,errors.optString(key));}
            fieldErrors.show(message,texts);
            status(fieldErrors.status());
            if(!fieldErrors.spoken().isEmpty())scroll.announceForAccessibility(fieldErrors.spoken());
        }
        void addPanel(View panel,Button toggle) {
            panels.add(new FieldPanels.Panel() {
                @Override public boolean holds(Object field) {
                    for(android.view.ViewParent parent=((View)field).getParent();parent!=null;parent=parent.getParent())if(parent==panel)return true;
                    return false;
                }
                @Override public boolean isOpen() { return panel.getVisibility()==View.VISIBLE; }
                @Override public void toggle() { toggle.callOnClick(); }
            });
        }
        void addField(JSONObject field,LinearLayout target,boolean filter) {
            String key=field.optString("key"),kind=field.optString("kind"),value=values.getOrDefault(key,field.optString("value"));
            if(!kind.equals("secure-text")) values.put(key,value);
            String label=field.optString("label"); boolean disabled=field.optBoolean("disabled"); View control; Consumer<String> showError;
            if(kind.equals("toggle")) {
                Switch toggle=new Switch(GofastrActivity.this);toggle.setText(label);appearance.apply(toggle,Appearance.Tone.BODY);toggle.setTextSize(15);toggle.setMinHeight(dp(52));toggle.setChecked(value.equals("true"));toggle.setOnCheckedChangeListener((v,checked)->changed(key,Boolean.toString(checked),filter));control=toggle;target.addView(control,new LinearLayout.LayoutParams(-1,-2));
            } else if(kind.equals("select")) {
                target.addView(sectionLabel(label));Button select=button(optionLabel(field,value),"native.field."+key,v->{
                    JSONArray opts=JSON.array(field,"options"); List<String> labels=new ArrayList<>();List<String> vals=new ArrayList<>();
                    for(int i=0;i<opts.length();i++){JSONObject opt=opts.optJSONObject(i);if(!opt.optBoolean("disabled")){labels.add(opt.optString("label"));vals.add(opt.optString("value"));}}
                    new AlertDialog.Builder(GofastrActivity.this).setTitle(label).setItems(labels.toArray(new String[0]),(d,which)->{((Button)v).setText(labels.get(which));changed(key,vals.get(which),filter);}).show();
                });select.setCompoundDrawablesRelative(null,null,appearance.icon("down",muted(),18),null);select.setCompoundDrawablePadding(dp(8));appearance.apply(select,Appearance.Tone.OUTLINE);select.setGravity(Gravity.START|Gravity.CENTER_VERTICAL);control=select;target.addView(control,new LinearLayout.LayoutParams(-1,-2));
            } else if(kind.equals("combobox")) {
                target.addView(sectionLabel(label));
                Button combo=button(pickerDisplayLabel(field,value),"native.field."+key,v->showComboboxDialog(field,key,(Button)v,filter));
                combo.setCompoundDrawablesRelative(null,null,appearance.icon("chevron",muted(),18),null);
                combo.setCompoundDrawablePadding(dp(8));
                appearance.apply(combo,Appearance.Tone.OUTLINE);
                combo.setGravity(Gravity.START|Gravity.CENTER_VERTICAL);
                control=combo;
                target.addView(control,new LinearLayout.LayoutParams(-1,-2));
            } else if(kind.equals("date") || kind.equals("time")) {
                target.addView(sectionLabel(label));Button date=button(value.isEmpty()?field.optString("placeholder","Choose"):value,"native.field."+key,v->{
                    Calendar now=Calendar.getInstance();String current=values.getOrDefault(key,"");
                    Consumer<String> set=next->{((Button)v).setText(next.isEmpty()?"Choose":next);changed(key,next,filter);};
                    if(kind.equals("date")) {
                        int y=now.get(Calendar.YEAR),m=now.get(Calendar.MONTH),d=now.get(Calendar.DAY_OF_MONTH);try{String[] parts=current.split("-");y=Integer.parseInt(parts[0]);m=Integer.parseInt(parts[1])-1;d=Integer.parseInt(parts[2]);}catch(Exception ignored){}
                        DatePickerDialog picker=new DatePickerDialog(GofastrActivity.this,(view,year,month,day)->set.accept(String.format(Locale.ROOT,"%04d-%02d-%02d",year,month+1,day)),y,m,d);picker.setButton(AlertDialog.BUTTON_NEUTRAL,"Clear",(dialog,which)->set.accept(""));picker.show();
                    }else {
                        int h=now.get(Calendar.HOUR_OF_DAY),m=now.get(Calendar.MINUTE);try{String[] parts=current.split(":");h=Integer.parseInt(parts[0]);m=Integer.parseInt(parts[1]);}catch(Exception ignored){}
                        TimePickerDialog picker=new TimePickerDialog(GofastrActivity.this,(view,hour,minute)->set.accept(String.format(Locale.ROOT,"%02d:%02d",hour,minute)),h,m,true);picker.setButton(AlertDialog.BUTTON_NEUTRAL,"Clear",(dialog,which)->set.accept(""));picker.show();
                    }
                });appearance.apply(date,Appearance.Tone.OUTLINE);date.setGravity(Gravity.START|Gravity.CENTER_VERTICAL);control=date;target.addView(control,new LinearLayout.LayoutParams(-1,-2));
            } else if(kind.equals("number")) {
                FormControls.NumberControl number=new FormControls.NumberControl(GofastrActivity.this,formStylist,field,value,()->!retired,next->changed(key,next,filter));
                fieldControls.put(key,number);control=number.inputView();target.addView(number.rootView(),new LinearLayout.LayoutParams(-1,-2));
            } else if(kind.equals("secure-text")) {
                values.remove(key);
                FormControls.SecureTextControl secure=new FormControls.SecureTextControl(GofastrActivity.this,formStylist,field,()->!retired,next->secureChanged(key,next));
                fieldControls.put(key,secure);secureControls.put(key,secure);control=secure.inputView();target.addView(secure.rootView(),new LinearLayout.LayoutParams(-1,-2));
            } else if(kind.equals("slider")) {
                FormControls.SliderControl slider=new FormControls.SliderControl(GofastrActivity.this,formStylist,field,value,()->this==current && !busy && !uncertain && !retired && presentation==null && !services.busy(),next->changed(key,next,filter));
                values.put(key,slider.value());fieldControls.put(key,slider);sliderControls.add(slider);control=slider.inputView();target.addView(slider.rootView(),new LinearLayout.LayoutParams(-1,-2));
            }else {
                boolean multiline=kind.equals("multiline");
                JSONObject formObj=screen==null?null:screen.optJSONObject("form");
                boolean documentField=formObj!=null && "document".equals(formObj.optString("style")) && !"detail".equals(field.optString("style"));
                boolean documentProse=isDocumentProseField(formObj,field);
                if(!documentField)target.addView(sectionLabel(label));
                EditText input=new EditText(GofastrActivity.this); input.setTextColor(ink());input.setHintTextColor(muted());input.setTextSize(documentProse && field.optString("style").equals("title")?28:(documentProse?18:16));
                input.setInputType(InputType.TYPE_CLASS_TEXT|InputType.TYPE_TEXT_FLAG_CAP_SENTENCES|(multiline?InputType.TYPE_TEXT_FLAG_MULTI_LINE:0));input.setSingleLine(!multiline);input.setGravity(Gravity.TOP|Gravity.START);if(multiline)input.setMinLines(documentProse?10:4);
                if(screen.has("protection")) {
                    input.setInputType(input.getInputType()|InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
                    input.setSaveEnabled(false);
                    if(android.os.Build.VERSION.SDK_INT>=26) {
                        input.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS);
                        input.setImeOptions(input.getImeOptions()|android.view.inputmethod.EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);
                    }
                }
                input.setHint(field.optString("placeholder",label));input.setText(value);input.setContentDescription(label);input.addTextChangedListener(watcher(next->changed(key,next,filter)));control=input;target.addView(control,new LinearLayout.LayoutParams(-1,-2));
                if(documentProse) {
                    appearance.typography(input,field.optString("style").equals("title")?Appearance.Tone.DOCUMENT_TITLE:Appearance.Tone.DOCUMENT_BODY);
                    input.setBackgroundColor(Color.TRANSPARENT);input.setPadding(0,dp(10),0,dp(14));
                }else {appearance.apply(input,Appearance.Tone.INPUT);input.setTextSize(16);input.setPadding(dp(12),dp(12),dp(12),dp(12));}
            }
            if(!fieldControls.containsKey(key)) {
                TextView error=FormControls.newErrorView(GofastrActivity.this,formStylist,key);
                control.setEnabled(!disabled);identify(control,"native.field."+key,error);
                target.addView(error,new LinearLayout.LayoutParams(-1,-2));
                showError=message->{error.setText(message);error.setVisibility(message.isEmpty()?View.GONE:View.VISIBLE);};
            } else showError=fieldControls.get(key)::setError;
            fieldErrors.put(key,new FieldErrors.Field() {
                @Override public String label() { return label; }
                @Override public void setError(String message) { showError.accept(message); }
                @Override public void open() { panels.open(control); }
                @Override public void reveal() {
                    // Room for the label above the control and the error below it.
                    control.post(()->control.requestRectangleOnScreen(new Rect(0,-dp(48),control.getWidth(),control.getHeight()+dp(48))));
                }
            });
            controls.put(key,control);
            fieldDefs.put(key,field);
        }
        void showComboboxDialog(JSONObject field,String key,Button trigger,boolean filter) {
            if(retired || field==null || field.optBoolean("disabled")) return;
            if(comboboxDialog!=null){comboboxDialog.dismiss();comboboxDialog=null;}
            Dialog dialog=new Dialog(GofastrActivity.this);
            comboboxDialog=dialog;
            dialog.setOnDismissListener(d->{if(comboboxDialog==dialog)comboboxDialog=null;});
            dialog.requestWindowFeature(Window.FEATURE_NO_TITLE);
            LinearLayout sheet=column();
            sheet.setPadding(dp(16),dp(14),dp(16),dp(16));
            sheet.setBackground(appearance.shape(background(),18,0));

            LinearLayout header=row();
            TextView heading=text(field.optString("label"),18);
            heading.setTypeface(Typeface.create("sans-serif",Typeface.BOLD));
            header.addView(heading,new LinearLayout.LayoutParams(0,-2,1));
            Button done=button("Done","native.combobox.done",v->dialog.dismiss());
            header.addView(done);
            sheet.addView(header,new LinearLayout.LayoutParams(-1,-2));

            LinearLayout searchRow=row();
            LinearLayout.LayoutParams searchRowLp=new LinearLayout.LayoutParams(-1,-2);
            searchRowLp.topMargin=dp(8);searchRowLp.bottomMargin=dp(8);
            EditText searchInput=new EditText(GofastrActivity.this);
            searchInput.setSingleLine(true);
            searchInput.setTextSize(16);
            String placeholder=field.optString("placeholder","");
            searchInput.setHint(placeholder.isEmpty()?"Search "+field.optString("label")+"…":placeholder);
            searchInput.setContentDescription("Search "+field.optString("label"));
            searchInput.setPadding(dp(12),dp(10),dp(12),dp(10));
            searchInput.setCompoundDrawablesRelative(appearance.icon("search",muted(),18),null,null,null);
            searchInput.setCompoundDrawablePadding(dp(8));
            appearance.apply(searchInput,Appearance.Tone.INPUT);
            identify(searchInput,"native.combobox.search");
            Button clearSearch=iconButton("Clear search","close","native.combobox.search.clear",v->searchInput.setText(""));
            clearSearch.setVisibility(View.GONE);
            searchRow.addView(searchInput,new LinearLayout.LayoutParams(0,-2,1));
            searchRow.addView(clearSearch);
            sheet.addView(searchRow,searchRowLp);

            String selectedVal=values.getOrDefault(key,field.optString("value",""));
            if(canClearCombobox(field,selectedVal)) {
                Button clearSel=button("Clear selection","native.combobox.clear",v->{
                    if(retired) return;
                    trigger.setText(pickerDisplayLabel(field,""));
                    changed(key,"",filter);
                    dialog.dismiss();
                });
                clearSel.setGravity(Gravity.START|Gravity.CENTER_VERTICAL);
                appearance.apply(clearSel,Appearance.Tone.ACTION);
                sheet.addView(clearSel,new LinearLayout.LayoutParams(-1,-2));
            }

            ScrollView scroller=new ScrollView(GofastrActivity.this);
            LinearLayout listBox=column();
            scroller.addView(listBox,new FrameLayout.LayoutParams(-1,-2));
            sheet.addView(scroller,new LinearLayout.LayoutParams(-1,0,1));

            TextView emptyView=text("No matches",15);
            appearance.apply(emptyView,Appearance.Tone.SECONDARY);
            emptyView.setGravity(Gravity.CENTER);
            emptyView.setPadding(dp(16),dp(24),dp(16),dp(24));
            identify(emptyView,"native.combobox.empty");
            emptyView.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            emptyView.setVisibility(View.GONE);
            sheet.addView(emptyView,new LinearLayout.LayoutParams(-1,-2));

            JSONArray allOptions=JSON.array(field,"options");
            Consumer<String> renderOptions=query->{
                listBox.removeAllViews();
                List<JSONObject> matches=filterComboboxOptions(allOptions,query);
                emptyView.setVisibility(matches.isEmpty()?View.VISIBLE:View.GONE);
                scroller.setVisibility(matches.isEmpty()?View.GONE:View.VISIBLE);
                String activeVal=values.getOrDefault(key,"");
                for(JSONObject opt:matches) {
                    String optVal=opt.optString("value","");
                    String optLabel=opt.optString("label",optVal);
                    boolean optDisabled=opt.optBoolean("disabled");
                    boolean isSelected=optVal.equals(activeVal);
                    Button item=button(optLabel,"native.combobox.option."+optVal,v->{
                        if(retired || optDisabled) return;
                        trigger.setText(optLabel);
                        changed(key,optVal,filter);
                        dialog.dismiss();
                    });
                    item.setGravity(Gravity.START|Gravity.CENTER_VERTICAL);
                    item.setEnabled(!optDisabled);
                    item.setSelected(isSelected);
                    item.setContentDescription(comboboxOptionDescription(optLabel,isSelected));
                    appearance.apply(item,optDisabled?Appearance.Tone.SECONDARY:Appearance.Tone.BODY);
                    if(isSelected) {
                        item.setCompoundDrawablesRelative(null,null,appearance.icon("check",accent(),18),null);
                        item.setCompoundDrawablePadding(dp(8));
                    }
                    listBox.addView(item,new LinearLayout.LayoutParams(-1,-2));
                }
            };
            renderOptions.accept("");
            searchInput.addTextChangedListener(watcher(q->{
                clearSearch.setVisibility(q.isEmpty()?View.GONE:View.VISIBLE);
                renderOptions.accept(q);
            }));

            dialog.setContentView(sheet);
            dialog.show();
            Window w=dialog.getWindow();
            if(w!=null) {
                w.setBackgroundDrawable(new ColorDrawable(Color.TRANSPARENT));
                w.setGravity(Gravity.BOTTOM);
                w.setLayout(-1,(int)(getResources().getDisplayMetrics().heightPixels*0.72));
            }
        }
        void adoptEditor(JSONObject reply,long sentRevision) {
            if(retired)return;
            JSONObject state=reply.optJSONObject("editor");if(state==null || sentRevision!=revision)return;
            editor=state;
            if(!state.optString("message").isEmpty())status(state.optString("message"));
            else if(state.optBoolean("restored")) { JSONObject draft=screen.optJSONObject("form").optJSONObject("draft"); if(draft!=null)status(draft.optString("restored")); }
            if(state.has("values")) {
                Map<String,String> latest=JSON.values(state.optJSONObject("values")); updating=true;
                for(Map.Entry<String,String> e:latest.entrySet()) {
                    if(secureControls.containsKey(e.getKey()) || e.getValue().equals(values.get(e.getKey())))continue; values.put(e.getKey(),e.getValue());View control=controls.get(e.getKey());
                    FormControls.FieldControl fieldControl=fieldControls.get(e.getKey());
                    if(fieldControl!=null) fieldControl.setValue(e.getValue());
                    else if(control instanceof EditText)((EditText)control).setText(e.getValue());
                    else if(control instanceof Switch)((Switch)control).setChecked(e.getValue().equals("true"));
                    else if(control instanceof Button){
                        JSONObject def=fieldDefs.get(e.getKey());
                        String defKind=def==null?"":def.optString("kind");
                        if("select".equals(defKind) || "combobox".equals(defKind)) ((Button)control).setText(pickerDisplayLabel(def,e.getValue()));
                        else ((Button)control).setText(e.getValue());
                    }
                }
                updating=false;
            }
        }
        private Grids.Host gridHost() {
            return new Grids.Host() {
                @Override public android.content.Context context() { return GofastrActivity.this; }
                @Override public int dp(int value) { return GofastrActivity.this.dp(value); }
                @Override public float density() { return getResources().getDisplayMetrics().density; }
                @Override public int availableWidthPx() { return Math.max(0, getResources().getDisplayMetrics().widthPixels - GofastrActivity.this.dp(40)); }
                @Override public boolean interactionsAllowed() { return GofastrActivity.this.interactionsAllowed(Frame.this); }
                @Override public void post(Runnable work) { main.post(work); }
                @Override public void onSelectionChanged() { revision++; }
                @Override public void status(String message) { Frame.this.status(message); }
                @Override public void navigate(String destination) { GofastrActivity.this.navigate(destination); }
                @Override public void identify(View view, String id) { GofastrActivity.identify(view, id); }
                @Override public void styleHeader(TextView view) { appearance.typography(view, Appearance.Tone.SECTION); view.setPadding(GofastrActivity.this.dp(4), GofastrActivity.this.dp(12), GofastrActivity.this.dp(4), GofastrActivity.this.dp(12)); if (android.os.Build.VERSION.SDK_INT >= 28) view.setAccessibilityHeading(true); }
                @Override public void styleFooter(TextView view) { view.setTextSize(12); appearance.apply(view, Appearance.Tone.SECONDARY); view.setPadding(GofastrActivity.this.dp(4), GofastrActivity.this.dp(16), GofastrActivity.this.dp(4), GofastrActivity.this.dp(8)); }
                @Override public void styleEmptyContainer(LinearLayout container) { appearance.apply(container, Appearance.Tone.SURFACE); container.setPadding(GofastrActivity.this.dp(24), GofastrActivity.this.dp(36), GofastrActivity.this.dp(24), GofastrActivity.this.dp(36)); }
                @Override public void styleEmptyTitle(TextView view) { view.setTextSize(18); view.setTypeface(null, Typeface.BOLD); appearance.apply(view, Appearance.Tone.BODY); }
                @Override public void styleEmptyHint(TextView view) { view.setTextSize(14); appearance.apply(view, Appearance.Tone.SECONDARY); }
                @Override public void styleTile(LinearLayout tile, boolean selected, boolean disabled) {
                    if (selected) tile.setBackground(appearance.ripple(dark() ? 0xff3b311f : 0xfff8eedb, 18, accent()));
                    else if (disabled) tile.setBackground(appearance.shape(appearance.subtle(), 18, 0));
                    else tile.setBackground(appearance.ripple(appearance.surface(), 18, appearance.border()));
                }
                @Override public void styleTitle(TextView view, boolean disabled) { view.setTextSize(16); appearance.apply(view, disabled ? Appearance.Tone.SECONDARY : Appearance.Tone.BODY); }
                @Override public void styleSubtitle(TextView view, boolean disabled) { view.setTextSize(13); appearance.apply(view, Appearance.Tone.SECONDARY); }
                @Override public void styleMetadata(TextView view, boolean disabled) { view.setTextSize(12); appearance.apply(view, Appearance.Tone.SECONDARY); view.setPadding(GofastrActivity.this.dp(6), GofastrActivity.this.dp(2), GofastrActivity.this.dp(6), GofastrActivity.this.dp(2)); view.setBackground(appearance.shape(appearance.subtle(), 10, 0)); }
                @Override public void styleCheckBox(CheckBox box) { appearance.apply(box, Appearance.Tone.BODY); }
                @Override public void styleIcon(TextView view, String iconName, boolean disabled) { view.setCompoundDrawables(appearance.icon(iconName, disabled ? muted() : accent(), 22), null, null, null); }
            };
        }
        private static final int VIRTUAL_LIST_THRESHOLD = 40;

        private boolean isVirtualListScreen(JSONObject list) {
            if (list == null || list.optJSONObject("grid") != null || screen == null) return false;
            if (screen.optJSONObject("form") != null || screen.optJSONObject("table") != null
                    || screen.optJSONObject("view") != null || screen.optJSONObject("composer") != null
                    || screen.has("loadEarlier") || screen.has("scrollTo")) return false;
            if (!screen.optString("text").isEmpty()) return false;
            JSONArray rich = screen.optJSONArray("richText");
            if (rich != null && rich.length() > 0) return false;
            if (JSON.array(screen, "media").length() > 0 || JSON.array(screen, "components").length() > 0) return false;
            return virtualListHost != null || SectionedLists.totalRowCount(list) >= VIRTUAL_LIST_THRESHOLD;
        }

        void syncVirtualListInteractive(boolean interactive) {
            if (virtualListAdapter != null && virtualListAdapter.setInteractive(interactive)) {
                virtualListAdapter.notifyDataSetChanged();
            }
        }

        private void ensureVirtualListHost() {
            if (virtualListHost != null) return;
            virtualListHost = column();
            virtualListHost.setPadding(dp(20), dp(12), dp(20), 0);
            identify(virtualListHost, "native.screen");

            virtualListTop = column();
            // Reparent existing top chrome (heading, prompt, status, search, filters, tools) above ListView
            // so EditText search retains focus and cursor state without nesting ListView in ScrollView.
            int rowsIndex = content.indexOfChild(rows);
            int moveCount = rowsIndex >= 0 ? rowsIndex : content.getChildCount();
            List<View> headerChildren = new ArrayList<>(moveCount);
            for (int i = 0; i < moveCount; i++) {
                headerChildren.add(content.getChildAt(i));
            }
            for (View child : headerChildren) {
                content.removeView(child);
                virtualListTop.addView(child);
            }
            VirtualListControls controls = new VirtualListControls();
            controls.addView(virtualListTop, new FrameLayout.LayoutParams(-1, -2));
            virtualListHost.addView(controls, new LinearLayout.LayoutParams(-1, -2));

            virtualListView = new ListView(GofastrActivity.this);
            virtualListView.setDivider(null);
            virtualListView.setDividerHeight(0);
            virtualListView.setSelector(new ColorDrawable(Color.TRANSPARENT));
            virtualListView.setClipToPadding(false);
            virtualListView.setPadding(0, 0, 0, dp(28));
            virtualListView.setItemsCanFocus(true);

            virtualFooterBox = column();
            virtualListView.addFooterView(virtualFooterBox, null, false);

            virtualListAdapter = new VirtualListAdapter();
            virtualListView.setAdapter(virtualListAdapter);
            virtualListHost.addView(virtualListView, new LinearLayout.LayoutParams(-1, 0, 1f));
            listRenderer.setInteractiveListener(this::syncVirtualListInteractive);
        }

        private void teardownVirtualListHost() {
            if (virtualListHost == null) return;
            listRenderer.setInteractiveListener(null);
            if (virtualListHeader != null && virtualListHeader.getParent() == virtualListTop) {
                virtualListTop.removeView(virtualListHeader);
            }
            if (virtualListTop != null) {
                int insertAt = content.indexOfChild(rows);
                if (insertAt < 0) insertAt = content.getChildCount();
                int count = virtualListTop.getChildCount();
                List<View> children = new ArrayList<>(count);
                for (int i = 0; i < count; i++) children.add(virtualListTop.getChildAt(i));
                virtualListTop.removeAllViews();
                for (View child : children) {
                    content.addView(child, insertAt++);
                }
            }
            virtualListHost.removeAllViews();
            virtualListHost = null;
            virtualListTop = null;
            virtualFooterBox = null;
            virtualListView = null;
            virtualListHeader = null;
            virtualListAdapter = null;
        }

        /** The controls above a virtual list. They scroll by themselves past half the height, so the rows stay in reach. */
        private final class VirtualListControls extends ScrollView {
            VirtualListControls() { super(GofastrActivity.this); }
            @Override protected void onMeasure(int widthSpec, int heightSpec) {
                super.onMeasure(widthSpec, View.MeasureSpec.getMode(heightSpec) == View.MeasureSpec.UNSPECIFIED ? heightSpec
                        : View.MeasureSpec.makeMeasureSpec(View.MeasureSpec.getSize(heightSpec) / 2, View.MeasureSpec.AT_MOST));
            }
        }

        /** Like captureReadingPlace, for a list whose rows out of view have no view. */
        ReadingPlace captureVirtualPlace() {
            ListView area = virtualListView;
            if (area == null || !area.isLaidOut() || area.getChildCount() == 0) return null;
            int first = area.getFirstVisiblePosition(), edge = area.getPaddingTop();
            if (first == 0 && area.getChildAt(0).getTop() >= edge) return null;
            List<SectionedLists.FlatItem> items = virtualListAdapter.items;
            String[] ids = virtualRowIds(items);
            int[] tops = new int[ids.length], heights = new int[ids.length];
            for (int i = 0, at = 0; i < items.size(); i++) {
                if (items.get(i).kind != SectionedLists.FlatItem.KIND_ROW) continue;
                View child = i < first ? null : area.getChildAt(i - first);
                if (child != null) {
                    tops[at] = child.getTop() - edge;
                    heights[at] = child.getHeight();
                }
                at++;
            }
            int viewport = area.getHeight() - edge - area.getPaddingBottom();
            int anchor = DragBoard.anchorIndex(tops, heights, viewport);
            return anchor < 0 ? null : new ReadingPlace(ids, tops, heights, viewport, anchor);
        }
        String[] virtualRowIds(List<SectionedLists.FlatItem> items) {
            List<String> ids = new ArrayList<>();
            for (SectionedLists.FlatItem item : items) if (item.kind == SectionedLists.FlatItem.KIND_ROW) ids.add(item.rowId);
            return ids.toArray(new String[0]);
        }
        int virtualPosition(List<SectionedLists.FlatItem> items, String rowId) {
            for (int i = 0; i < items.size(); i++) {
                if (items.get(i).kind == SectionedLists.FlatItem.KIND_ROW && rowId.equals(items.get(i).rowId)) return i;
            }
            return -1;
        }
        /** Keeps the anchor row in place. ListView alone keeps the position, which another row may hold after a refresh. */
        void restoreVirtualPlace(ReadingPlace place, List<SectionedLists.FlatItem> before, List<SectionedLists.FlatItem> after) {
            if (place == null) return;
            String[] now = virtualRowIds(after);
            Set<String> there = new HashSet<>(Arrays.asList(now));
            boolean[] present = new boolean[place.ids.length];
            for (int i = 0; i < present.length; i++) present[i] = there.contains(place.ids[i]);
            int anchor = DragBoard.keptAnchorIndex(place.ids, place.tops, place.heights, place.viewport, now, present);
            if (anchor < 0) return;
            int position = virtualPosition(after, place.ids[anchor]);
            if (position != virtualPosition(before, place.ids[anchor])) virtualListView.setSelectionFromTop(position, place.tops[anchor]);
        }

        private void renderVirtualList(JSONObject list, ReadingPlace place) {
            ensureVirtualListHost();
            rows.removeAllViews();
            rowViews.clear();

            String headerText = list.optString("header");
            if (!headerText.isEmpty()) {
                if (virtualListHeader == null) {
                    virtualListHeader = sectionLabel(headerText);
                    virtualListHeader.setPadding(dp(4), dp(12), dp(4), dp(12));
                    virtualListTop.addView(virtualListHeader);
                } else {
                    virtualListHeader.setText(headerText);
                    virtualListHeader.setVisibility(View.VISIBLE);
                }
            } else if (virtualListHeader != null) {
                virtualListHeader.setVisibility(View.GONE);
            }

            List<JSONObject> orderedRows = new ArrayList<>();
            List<SectionedLists.FlatItem> flatItems = SectionedLists.flattenItems(list, orderedRows);
            JSONObject selection = list.optJSONObject("selection");
            LinkedHashSet<String> selected = SectionedLists.reconcileSelection(selection, orderedRows, values);
            String selectionKey = selection == null ? "" : selection.optString("key");
            boolean showSelection = selection != null && (selectionMode || !selected.isEmpty());
            String reorderAction = JSON.array(list, "sections").length() > 0 ? "" : list.optString("reorderAction");

            virtualFooterBox.removeAllViews();
            if (orderedRows.isEmpty() && !list.optString("empty").isEmpty()) {
                LinearLayout empty = column();
                appearance.apply(empty, Appearance.Tone.SURFACE);
                empty.setGravity(Gravity.CENTER);
                empty.setPadding(dp(24), dp(36), dp(24), dp(36));
                TextView symbol = text("", 24);
                symbol.setCompoundDrawables(null, appearance.icon("notes", accent(), 32), null, null);
                symbol.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
                empty.addView(symbol);
                String[] message = list.optString("empty").split("\n", 2);
                TextView heading = text(message[0], 18);
                heading.setTypeface(null, Typeface.BOLD);
                heading.setGravity(Gravity.CENTER);
                empty.addView(heading);
                if (message.length > 1) {
                    TextView hint = text(message[1], 14);
                    appearance.apply(hint, Appearance.Tone.SECONDARY);
                    hint.setGravity(Gravity.CENTER);
                    empty.addView(hint);
                }
                virtualFooterBox.addView(empty, new LinearLayout.LayoutParams(-1, -2));
            }

            String footerText = list.optString("footer");
            if (!footerText.isEmpty()) {
                TextView footer = text(footerText, 12);
                appearance.apply(footer, Appearance.Tone.SECONDARY);
                footer.setPadding(dp(4), dp(16), dp(4), dp(8));
                virtualFooterBox.addView(footer);
            }
            JSONObject paging = list.optJSONObject("paging");
            if (paging != null && !paging.optString("next").isEmpty()) {
                String pagingKey = paging.optString("key");
                String next = paging.optString("next");
                virtualFooterBox.addView(button(paging.optString("label"), "native.paging", v -> {
                    values.put(pagingKey, next);
                    revision++;
                    refresh(Frame.this);
                }));
            }

            List<SectionedLists.FlatItem> before = virtualListAdapter.items;
            virtualListAdapter.update(flatItems, showSelection, selectionKey, selected, reorderAction, GofastrActivity.this.canAct(Frame.this));
            restoreVirtualPlace(place, before, flatItems);
        }

        private final class VirtualRowHolder {
            final FrameLayout container;
            final LinearLayout line;
            final CheckBox checkBox;
            final TextView icon;
            final LinearLayout labels;
            final TextView title;
            final TextView subtitle;
            final TextView metadata;
            final Button moveUp;
            final Button moveDown;
            final Button more;
            final TextView chevron;
            boolean bindingCheck;
            String rowId = "";
            boolean enabled = true;

            VirtualRowHolder(boolean withSwipe) {
                container = new FrameLayout(GofastrActivity.this);
                container.setPadding(0, 0, 0, dp(8));
                line = row();
                line.setMinimumHeight(dp(80));
                line.setPadding(dp(12), dp(4), dp(4), dp(4));

                checkBox = new CheckBox(GofastrActivity.this);
                appearance.apply(checkBox, Appearance.Tone.BODY);
                line.addView(checkBox);

                icon = text("", 18);
                icon.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
                icon.setPadding(0, 0, dp(12), 0);
                line.addView(icon);

                labels = column();
                title = text("", 17);
                title.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
                title.setPadding(dp(4), dp(4), dp(4), dp(3));
                labels.addView(title);

                subtitle = text("", 14);
                appearance.apply(subtitle, Appearance.Tone.SECONDARY);
                subtitle.setMaxLines(2);
                subtitle.setEllipsize(android.text.TextUtils.TruncateAt.END);
                subtitle.setPadding(dp(4), dp(2), dp(4), dp(2));
                labels.addView(subtitle);

                metadata = text("", 12);
                appearance.apply(metadata, Appearance.Tone.SECONDARY);
                metadata.setPadding(dp(4), dp(5), dp(4), dp(2));
                labels.addView(metadata);

                labels.setPadding(dp(4), dp(8), dp(4), dp(10));
                line.addView(labels, new LinearLayout.LayoutParams(0, -2, 1));

                moveUp = button("Move up", "", v -> {});
                line.addView(moveUp);
                moveDown = button("Move down", "", v -> {});
                line.addView(moveDown);

                more = iconButton("Actions", "more", "", v -> {});
                line.addView(more);

                chevron = text("", 16);
                chevron.setCompoundDrawables(appearance.icon("chevron", muted(), 18), null, null, null);
                chevron.setPadding(dp(8), 0, dp(12), 0);
                chevron.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
                line.addView(chevron);

                if (!withSwipe) {
                    container.addView(line, new FrameLayout.LayoutParams(-1, -2));
                }
            }
        }

        private void restoreVirtualListFocus(SectionedLists.FocusTarget keyboardFocus,
                                             SectionedLists.FocusTarget accessibilityFocus) {
            if (virtualListView == null) return;
            restoreVirtualListTarget(keyboardFocus, false);
            restoreVirtualListTarget(accessibilityFocus, true);
        }

        private void restoreVirtualListTarget(SectionedLists.FocusTarget target, boolean accessibility) {
            if (target == null || virtualListView == null) return;
            int count = virtualListView.getChildCount();
            for (int i = 0; i < count; i++) {
                View child = virtualListView.getChildAt(i);
                if (child == null || !(child.getTag() instanceof VirtualRowHolder)) continue;
                VirtualRowHolder holder = (VirtualRowHolder) child.getTag();
                if (!target.rowId.equals(holder.rowId)) continue;
                SectionedLists.restoreTarget(
                        holder.labels, holder.checkBox, holder.more, holder.moveUp, holder.moveDown,
                        holder.enabled, target, accessibility);
                return;
            }
        }

        private final class VirtualListAdapter extends BaseAdapter {
            private static final int TYPE_SECTION = 0;
            private static final int TYPE_ROW = 1;
            private static final int TYPE_SWIPE_ROW = 2;

            private List<SectionedLists.FlatItem> items = Collections.emptyList();
            private boolean showSelection;
            private String selectionKey = "";
            private LinkedHashSet<String> selected = new LinkedHashSet<>();
            private String reorderAction = "";
            private boolean interactive = true;

            void update(List<SectionedLists.FlatItem> nextItems, boolean showSelection,
                        String selectionKey, LinkedHashSet<String> selected,
                        String reorderAction, boolean interactive) {
                SectionedLists.FocusTarget keyboardFocus = listRenderer.captureKeyboardFocus(virtualListView);
                SectionedLists.FocusTarget accessibilityFocus = listRenderer.captureAccessibilityFocus(virtualListView);
                this.items = nextItems;
                this.showSelection = showSelection;
                this.selectionKey = selectionKey;
                this.selected = selected;
                this.reorderAction = reorderAction == null ? "" : reorderAction;
                this.interactive = interactive;
                notifyDataSetChanged();
                if (virtualListView != null && (keyboardFocus != null || accessibilityFocus != null)) {
                    virtualListView.post(() -> restoreVirtualListFocus(keyboardFocus, accessibilityFocus));
                }
            }

            boolean setInteractive(boolean next) {
                if (this.interactive == next) return false;
                this.interactive = next;
                return true;
            }

            @Override public int getCount() { return items.size(); }
            @Override public Object getItem(int position) { return items.get(position); }
            @Override public long getItemId(int position) { return position; }
            @Override public int getViewTypeCount() { return 3; }

            @Override public int getItemViewType(int position) {
                SectionedLists.FlatItem entry = items.get(position);
                if (entry.kind == SectionedLists.FlatItem.KIND_SECTION) return TYPE_SECTION;
                JSONArray trailing = JSON.array(entry.row, "trailingActions");
                JSONArray leading = JSON.array(entry.row, "leadingActions");
                return (trailing.length() + leading.length() > 0) ? TYPE_SWIPE_ROW : TYPE_ROW;
            }

            @Override public View getView(int position, View convertView, ViewGroup parent) {
                SectionedLists.FlatItem entry = items.get(position);
                int type = getItemViewType(position);
                if (type == TYPE_SECTION) {
                    TextView heading;
                    if (convertView instanceof TextView) {
                        heading = (TextView) convertView;
                    } else {
                        heading = sectionLabel("");
                        heading.setPadding(dp(4), dp(16), dp(4), dp(8));
                        SectionedLists.markAccessibilityHeading(heading);
                    }
                    heading.setText(entry.sectionHeader);
                    identify(heading, "native.section." + entry.sectionId);
                    return heading;
                }

                JSONObject item = entry.row;
                String id = entry.rowId;
                String titleText = item.optString("title");
                boolean disabled = item.optBoolean("disabled");
                boolean withSwipe = (type == TYPE_SWIPE_ROW);

                VirtualRowHolder holder;
                if (convertView != null && convertView.getTag() instanceof VirtualRowHolder) {
                    holder = (VirtualRowHolder) convertView.getTag();
                } else {
                    holder = new VirtualRowHolder(withSwipe);
                    holder.container.setTag(holder);
                }
                holder.rowId = id;
                holder.enabled = !disabled;

                appearance.apply(holder.line, Appearance.Tone.SURFACE);

                if (showSelection) {
                    holder.checkBox.setVisibility(View.VISIBLE);
                    holder.bindingCheck = true;
                    holder.checkBox.setOnCheckedChangeListener(null);
                    holder.checkBox.setChecked(selected.contains(id));
                    holder.checkBox.setEnabled(!disabled);
                    holder.checkBox.setContentDescription("Select " + titleText);
                    identify(holder.checkBox, "native.selection." + id);
                    holder.bindingCheck = false;
                    holder.checkBox.setOnCheckedChangeListener((view, checked) -> {
                        if (holder.bindingCheck) return;
                        if (checked) selected.add(id);
                        else selected.remove(id);
                        values.put(selectionKey, SectionedLists.encodeSelection(selected));
                        revision++;
                    });
                } else {
                    holder.checkBox.setVisibility(View.GONE);
                    holder.checkBox.setOnCheckedChangeListener(null);
                }

                String iconName = item.optString("icon");
                if (!iconName.isEmpty()) {
                    holder.icon.setVisibility(View.VISIBLE);
                    holder.icon.setCompoundDrawables(appearance.icon(iconName, accent(), 24), null, null, null);
                } else {
                    holder.icon.setVisibility(View.GONE);
                    holder.icon.setCompoundDrawables(null, null, null, null);
                }

                holder.title.setText(titleText);
                String subtitleText = item.optString("subtitle");
                if (!subtitleText.isEmpty()) {
                    holder.subtitle.setVisibility(View.VISIBLE);
                    holder.subtitle.setText(subtitleText);
                } else {
                    holder.subtitle.setVisibility(View.GONE);
                }
                String metadataText = item.optString("metadata");
                if (!metadataText.isEmpty()) {
                    holder.metadata.setVisibility(View.VISIBLE);
                    holder.metadata.setText(metadataText);
                } else {
                    holder.metadata.setVisibility(View.GONE);
                }

                holder.labels.setEnabled(!disabled);
                holder.labels.setFocusable(!disabled);
                identify(holder.labels, "native.row." + id);
                String destination = item.optString("destination");
                holder.labels.setOnClickListener(v -> {
                    if (!disabled) navigate(destination);
                });

                boolean reorderable = !reorderAction.isEmpty();
                if (reorderable) {
                    boolean canUp = !entry.upNeighbor.isEmpty();
                    boolean canDown = !entry.downNeighbor.isEmpty();
                    holder.moveUp.setVisibility(View.VISIBLE);
                    holder.moveUp.setContentDescription("Move " + titleText + " up");
                    identify(holder.moveUp, "native.row.moveUp." + id);
                    holder.moveUp.setEnabled(interactive && canUp);
                    holder.moveUp.setOnClickListener(v -> {
                        if (!GofastrActivity.this.canAct(Frame.this) || !canUp) return;
                        if (v.isFocused()) listRenderer.rememberRowFocus(id);
                        Map<String, String> extra = new LinkedHashMap<>();
                        extra.put("row", id);
                        extra.put("moveBefore", entry.upNeighbor);
                        action(Frame.this, reorderAction, extra, listRenderer::clearPendingFocus);
                    });

                    holder.moveDown.setVisibility(View.VISIBLE);
                    holder.moveDown.setContentDescription("Move " + titleText + " down");
                    identify(holder.moveDown, "native.row.moveDown." + id);
                    holder.moveDown.setEnabled(interactive && canDown);
                    holder.moveDown.setOnClickListener(v -> {
                        if (!GofastrActivity.this.canAct(Frame.this) || !canDown) return;
                        if (v.isFocused()) listRenderer.rememberRowFocus(id);
                        Map<String, String> extra = new LinkedHashMap<>();
                        extra.put("row", id);
                        extra.put("moveAfter", entry.downNeighbor);
                        action(Frame.this, reorderAction, extra, listRenderer::clearPendingFocus);
                    });
                } else {
                    holder.moveUp.setVisibility(View.GONE);
                    holder.moveDown.setVisibility(View.GONE);
                }

                if (withSwipe) {
                    JSONArray trailing = JSON.array(item, "trailingActions");
                    JSONArray leading = JSON.array(item, "leadingActions");
                    ArrayList<JSONObject> menuActions = new ArrayList<>(leading.length() + trailing.length());
                    for (int j = 0; j < leading.length(); j++) menuActions.add(leading.optJSONObject(j));
                    for (int j = 0; j < trailing.length(); j++) menuActions.add(trailing.optJSONObject(j));
                    if (holder.line.getParent() instanceof ViewGroup) {
                        ((ViewGroup) holder.line.getParent()).removeView(holder.line);
                    }
                    holder.container.removeAllViews();
                    SwipeRow swipe = new SwipeRow(GofastrActivity.this, holder.line, id, leading, trailing,
                            () -> GofastrActivity.this.canAct(Frame.this) && !selectionMode && !disabled,
                            selectedAction -> {
                                listRenderer.rememberRowFocus(id);
                                action(Frame.this, selectedAction.optString("id"), Collections.singletonMap("row", id), listRenderer::clearPendingFocus);
                            },
                            opened -> {
                                if (revealedRow != null && revealedRow != opened) revealedRow.close();
                                revealedRow = opened;
                            });
                    holder.more.setVisibility(View.VISIBLE);
                    holder.more.setContentDescription("Actions for " + titleText);
                    identify(holder.more, "native.row.actions." + id);
                    holder.more.setEnabled(!disabled && !selectionMode);
                    holder.more.setOnClickListener(v -> {
                        swipe.close();
                        showActionMenu(v, menuActions, Collections.singletonMap("row", id), () -> GofastrActivity.this.canAct(Frame.this), a -> {
                            if (GofastrActivity.this.canAct(Frame.this) && !disabled) {
                                listRenderer.rememberRowFocus(id);
                                action(Frame.this, a.optString("id"), Collections.singletonMap("row", id), listRenderer::clearPendingFocus);
                            }
                        });
                    });
                    holder.chevron.setVisibility(View.GONE);
                    holder.container.addView(swipe, new FrameLayout.LayoutParams(-1, -2));
                } else {
                    holder.more.setVisibility(View.GONE);
                    holder.chevron.setVisibility(reorderable ? View.GONE : View.VISIBLE);
                }

                return holder.container;
            }
        }

        private void renderList(JSONObject list, ReadingPlace place) {
            if (isVirtualListScreen(list)) {
                renderVirtualList(list, place);
                return;
            }
            teardownVirtualListHost();
            rowViews.clear();
            SectionedLists.RenderResult rendered=listRenderer.render(rows,list,values,new SectionedLists.Host() {
                @Override public boolean canAct(){return GofastrActivity.this.canAct(Frame.this);}
                @Override public boolean selectionMode(){return selectionMode;}
                @Override public TextView createListHeader(String text){TextView header=sectionLabel(text);header.setPadding(dp(4),dp(12),dp(4),dp(12));return header;}
                @Override public TextView createSectionHeader(String id,String text){TextView header=sectionLabel(text);header.setPadding(dp(4),dp(16),dp(4),dp(8));identify(header,"native.section."+id);return header;}
                @Override public View createEmptyView(String emptyText){
                    LinearLayout empty=column();appearance.apply(empty,Appearance.Tone.SURFACE);empty.setGravity(Gravity.CENTER);empty.setPadding(dp(24),dp(36),dp(24),dp(36));
                    TextView symbol=text("",24);symbol.setCompoundDrawables(null,appearance.icon("notes",accent(),32),null,null);symbol.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);empty.addView(symbol);
                    String[] message=emptyText.split("\n",2);TextView heading=text(message[0],18);heading.setTypeface(null,Typeface.BOLD);heading.setGravity(Gravity.CENTER);empty.addView(heading);
                    if(message.length>1){TextView hint=text(message[1],14);appearance.apply(hint,Appearance.Tone.SECONDARY);hint.setGravity(Gravity.CENTER);empty.addView(hint);}
                    return empty;
                }
                @Override public TextView createFooterView(String text){TextView footer=text(text,12);appearance.apply(footer,Appearance.Tone.SECONDARY);footer.setPadding(dp(4),dp(16),dp(4),dp(8));return footer;}
                @Override public Button createPagingButton(String label,Runnable onClick){return button(label,"native.paging",v->onClick.run());}
                @Override public CheckBox createSelectionCheckBox(String rowId,String title,boolean checked,boolean enabled){
                    CheckBox check=new CheckBox(GofastrActivity.this);appearance.apply(check,Appearance.Tone.BODY);check.setChecked(checked);check.setEnabled(enabled);check.setContentDescription("Select "+title);identify(check,"native.selection."+rowId);return check;
                }
                @Override public Button createReorderButton(String label,String contentDescription,String viewId,boolean enabled,Runnable onClick){
                    Button b=button(label,viewId,v->onClick.run());b.setContentDescription(contentDescription);b.setEnabled(enabled);return b;
                }
                @Override public View createRowContent(JSONObject item,CheckBox checkBox,Button moveUp,Button moveDown,SectionedLists.RowHandle handle){
                    String id=item.optString("id");boolean disabled=item.optBoolean("disabled");
                    LinearLayout line=row();line.setMinimumHeight(dp(80));line.setPadding(dp(12),dp(4),dp(4),dp(4));appearance.apply(line,Appearance.Tone.SURFACE);
                    if(checkBox!=null)line.addView(checkBox);
                    if(!item.optString("icon").isEmpty()){TextView icon=text("",18);icon.setCompoundDrawables(appearance.icon(item.optString("icon"),accent(),24),null,null,null);icon.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);icon.setPadding(0,0,dp(12),0);line.addView(icon);}
                    LinearLayout labels=column();TextView title=text(item.optString("title"),17);title.setTypeface(Typeface.create("sans-serif-medium",Typeface.NORMAL));title.setPadding(dp(4),dp(4),dp(4),dp(3));labels.addView(title);
                    if(!item.optString("subtitle").isEmpty()){TextView subtitle=text(item.optString("subtitle"),14);appearance.apply(subtitle,Appearance.Tone.SECONDARY);subtitle.setMaxLines(2);subtitle.setEllipsize(android.text.TextUtils.TruncateAt.END);subtitle.setPadding(dp(4),dp(2),dp(4),dp(2));labels.addView(subtitle);}
                    if(!item.optString("metadata").isEmpty()){TextView metadata=text(item.optString("metadata"),12);appearance.apply(metadata,Appearance.Tone.SECONDARY);metadata.setPadding(dp(4),dp(5),dp(4),dp(2));labels.addView(metadata);}
                    labels.setPadding(dp(4),dp(8),dp(4),dp(10));labels.setEnabled(!disabled);labels.setFocusable(!disabled);identify(labels,"native.row."+id);labels.setOnClickListener(v->{if(!disabled)navigate(item.optString("destination"));});line.addView(labels,new LinearLayout.LayoutParams(0,-2,1));
                    handle.focusView=labels;
                    if(moveUp!=null)line.addView(moveUp);
                    if(moveDown!=null)line.addView(moveDown);
                    JSONArray trailing=JSON.array(item,"trailingActions"),leading=JSON.array(item,"leadingActions");
                    View rowView=line;
                    if(trailing.length()+leading.length()>0) {
                        SwipeRow swipe=new SwipeRow(GofastrActivity.this,line,id,leading,trailing,
                                ()->GofastrActivity.this.canAct(Frame.this) && !selectionMode && !disabled,
                                selectedAction->{listRenderer.rememberRowFocus(id);action(Frame.this,selectedAction.optString("id"),Collections.singletonMap("row",id),listRenderer::clearPendingFocus);},
                                opened->{
                                    if(revealedRow!=null && revealedRow!=opened)revealedRow.close();
                                    revealedRow=opened;
                                });
                        ArrayList<JSONObject> menuActions=new ArrayList<>();
                        for(int j=0;j<leading.length();j++)menuActions.add(leading.optJSONObject(j));
                        for(int j=0;j<trailing.length();j++)menuActions.add(trailing.optJSONObject(j));
                        Button more=iconButton("Actions for "+item.optString("title"),"more",
                                "native.row.actions."+id,v->{
                                    swipe.close();
                                    showActionMenu(v,menuActions,Collections.singletonMap("row",id),()->GofastrActivity.this.canAct(Frame.this),a->{
                                        if(GofastrActivity.this.canAct(Frame.this) && !disabled) {
                                            listRenderer.rememberRowFocus(id);
                                            action(Frame.this,a.optString("id"),Collections.singletonMap("row",id),listRenderer::clearPendingFocus);
                                        }
                                    });
                                });
                        more.setEnabled(!disabled && !selectionMode);
                        handle.actionsView=more;
                        line.addView(more);
                        rowView=swipe;
                    } else if(moveUp==null && moveDown==null) {
                        TextView chevron=text("",16);chevron.setCompoundDrawables(appearance.icon("chevron",muted(),18),null,null,null);chevron.setPadding(dp(8),0,dp(12),0);chevron.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);line.addView(chevron);
                    }
                    rowViews.put(id,rowView);
                    return rowView;
                }
                @Override public void onSelectionChanged(String key,String encodedJson){values.put(key,encodedJson);revision++;}
                @Override public void onReorder(String actionId,Map<String,String> extra){action(Frame.this,actionId,extra,listRenderer::clearPendingFocus);}
                @Override public void onLoadMore(String key,String next){values.put(key,next);revision++;refresh(Frame.this);}
                @Override public void addListChild(LinearLayout container,View child,boolean rowSpacing){
                    if(rowSpacing){LinearLayout.LayoutParams layout=new LinearLayout.LayoutParams(-1,-2);layout.bottomMargin=dp(8);container.addView(child,layout);}
                    else if(child instanceof LinearLayout)container.addView(child,new LinearLayout.LayoutParams(-1,-2));
                    else container.addView(child);
                }
            });
            if(rendered.restoredFocus!=null)retainedFocus=rendered.restoredFocus;
            else if(rendered.hadFocusInsideList)retainedFocus=null;
        }
        // --- Opening at an item, keeping the reading place, loading earlier content ---

        final Map<String,View> rowViews=new HashMap<>();
        String appliedScrollKey="", firedEarlierPage="";
        long earlierRetryAt=0L;
        android.view.ViewTreeObserver.OnScrollChangedListener earlierListener;
        View.OnAttachStateChangeListener earlierAttach;
        View earlierRoot;

        /**
         * What a refresh needs to put the reader back: every item of the main scroll area in
         * document order, and for the ones on display how far each is from the top of the area.
         * key and top are the first visible row or node, which anchors the place when nothing moved.
         */
        final class ReadingPlace {
            final String key; final int top;
            final String[] ids; final int[] tops, heights; final int viewport;
            ReadingPlace(String[] ids,int[] tops,int[] heights,int viewport,int anchor){this.ids=ids;this.tops=tops;this.heights=heights;this.viewport=viewport;key=ids[anchor];top=tops[anchor];}
        }
        Map<String,View> readingItems() {
            Map<String,View> items=new HashMap<>(rowViews);
            if(viewTree!=null) viewTree.collectNodeViews(items);
            return items;
        }
        int topIn(ScrollView area,View item) {
            int[] a=new int[2], b=new int[2];
            area.getLocationOnScreen(a); item.getLocationOnScreen(b);
            return b[1]-a[1]-area.getPaddingTop();
        }
        /** The child indexes that lead from area down to item; null when item is not inside area. */
        int[] pathIn(View area,View item) {
            int depth=0;
            for(android.view.ViewParent up=item.getParent(); ; up=up.getParent()) {
                if(!(up instanceof ViewGroup)) return null;
                depth++;
                if(up==area) break;
            }
            int[] path=new int[depth];
            View at=item;
            for(int i=depth-1;i>=0;i--){ViewGroup up=(ViewGroup)at.getParent();path[i]=up.indexOfChild(at);at=up;}
            return path;
        }
        /** The IDs of the items inside area in document order, which is the order of their views. */
        String[] documentOrder(View area,Map<String,View> items) {
            ArrayList<String> ids=new ArrayList<>(); Map<String,int[]> paths=new HashMap<>();
            for(Map.Entry<String,View> entry:items.entrySet()) {
                int[] path=entry.getValue()==null?null:pathIn(area,entry.getValue());
                if(path!=null){ids.add(entry.getKey());paths.put(entry.getKey(),path);}
            }
            Collections.sort(ids,(x,y)->{int order=DragBoard.compareOrder(paths.get(x),paths.get(y));return order!=0?order:x.compareTo(y);});
            return ids.toArray(new String[0]);
        }
        /** Null when there is no place to keep: at the very top, or at the end of an AutoScroll screen. */
        ReadingPlace captureReadingPlace() {
            if(virtualListHost!=null) return this!=current || retired?null:captureVirtualPlace();
            ScrollView area=activeComposerScrollView();
            if(this!=current || retired || area==null || !area.isLaidOut() || screen==null) return null;
            JSONObject composer=screen.optJSONObject("composer");
            if(composer!=null && composer.optBoolean("autoScroll",false) && isScrollNearBottom()) return null;
            // At the very top new rows above should show, unless they are an earlier page.
            if(area.getScrollY()<=0 && !screen.has("loadEarlier")) return null;
            Map<String,View> items=readingItems();
            String[] ids=documentOrder(area,items);
            int[] tops=new int[ids.length], heights=new int[ids.length];
            for(int i=0;i<ids.length;i++) {
                View item=items.get(ids[i]);
                if(item.getHeight()<=0 || !item.isShown()) continue;
                tops[i]=topIn(area,item);heights[i]=item.getHeight();
            }
            int viewport=area.getHeight()-area.getPaddingTop()-area.getPaddingBottom();
            int anchor=DragBoard.anchorIndex(tops,heights,viewport);
            return anchor<0?null:new ReadingPlace(ids,tops,heights,viewport,anchor);
        }
        /**
         * Scrolls so an item that was on display is where it was. Only an item that kept its
         * order among the others anchors the place: a row that moved to the top or the end, or
         * was removed, does not take the reader with it.
         */
        void restoreReadingPlace(ReadingPlace place) {
            ScrollView area=activeComposerScrollView();
            if(place==null || area==null || area.getChildCount()==0) return;
            Map<String,View> items=readingItems();
            String[] now=documentOrder(area,items);
            boolean[] present=new boolean[place.ids.length];
            for(int i=0;i<present.length;i++){View item=items.get(place.ids[i]);present[i]=item!=null && item.getHeight()>0;}
            int anchor=DragBoard.keptAnchorIndex(place.ids,place.tops,place.heights,place.viewport,now,present);
            if(anchor<0) return;
            int viewport=area.getHeight()-area.getPaddingTop()-area.getPaddingBottom();
            int at=area.getScrollY();
            // Held to the scroll range, so rows removed near the end leave no blank space below.
            int next=DragBoard.clampOffset(at+topIn(area,items.get(place.ids[anchor]))-place.tops[anchor],area.getChildAt(0).getHeight()-viewport);
            if(next==at) return;
            // A fling still running would put its own offset back on the next frame.
            stopScroll(area);
            area.scrollTo(0,next);
        }
        /**
         * Ends a fling or a smooth scroll of area. ScrollView has no call for it: the first
         * smoothScrollBy replaces the animation, the second comes within ScrollView's
         * ANIMATED_SCROLL_GAP and aborts it.
         */
        void stopScroll(ScrollView area) {
            area.smoothScrollBy(0,0);
            area.smoothScrollBy(0,0);
        }
        String scrollToKey() {
            JSONObject target=screen==null?null:screen.optJSONObject("scrollTo");
            return target==null?"":DragBoard.scrollKey(target.optString("id",""),target.optString("position",""),target.optBoolean("highlight",false),target.optString("token",""));
        }
        /** Scrolls the ScrollTo item to the top or the center of its scroll area. An ID that is not on the screen moves nothing. */
        boolean revealScrollTarget(JSONObject target) {
            View item=readingItems().get(target.optString("id",""));
            if(item==null || item.getHeight()<=0) return false;
            ScrollView area=null;
            for(android.view.ViewParent up=item.getParent(); up instanceof View && area==null; up=up.getParent()) if(up instanceof ScrollView) area=(ScrollView)up;
            if(area==null) return false;
            // Outer and sideways areas first, far enough to show it; then its own area exactly.
            item.requestRectangleOnScreen(new android.graphics.Rect(0,0,item.getWidth(),item.getHeight()),true);
            int viewport=area.getHeight()-area.getPaddingTop()-area.getPaddingBottom();
            area.scrollBy(0,DragBoard.revealDelta(target.optString("position",""),topIn(area,item),item.getHeight(),viewport));
            if(target.optBoolean("highlight",false)) highlightScrollTarget(item);
            return true;
        }
        void highlightScrollTarget(View item) {
            ColorDrawable tint=new ColorDrawable((accent()&0x00FFFFFF)|0x3D000000);
            tint.setBounds(0,0,item.getWidth(),item.getHeight());
            item.getOverlay().add(tint);
            // With system animations off the tint appears and leaves without a fade.
            if(android.os.Build.VERSION.SDK_INT>=26 && !android.animation.ValueAnimator.areAnimatorsEnabled()) {
                item.postDelayed(()->item.getOverlay().remove(tint),1500);
                return;
            }
            android.animation.ValueAnimator fade=android.animation.ValueAnimator.ofInt(0x3D,0);
            fade.setStartDelay(800); fade.setDuration(700);
            fade.addUpdateListener(a->{tint.setAlpha((Integer)a.getAnimatedValue());item.invalidate();});
            fade.addListener(new android.animation.AnimatorListenerAdapter(){@Override public void onAnimationEnd(android.animation.Animator a){item.getOverlay().remove(tint);}});
            fade.start();
        }
        /** True when ScrollTo holds a value this screen has not scrolled to yet. */
        boolean hasNewScrollTo() { return !scrollToKey().equals(appliedScrollKey) && !scrollToKey().isEmpty(); }
        /**
         * After the content changed: before the next frame is drawn, put the reading place back,
         * honor a new ScrollTo and ask for an earlier page when the reader is near the top.
         * A screen that is not on display yet waits: show() settles it once it is attached,
         * and its ScrollTo stays new until then.
         */
        void settleReadingPlace(ReadingPlace place) {
            watchEarlier();
            View host=displayRoot();
            if(this!=current || host==null || !host.isAttachedToWindow()) return;
            String key=scrollToKey();
            JSONObject target=key.equals(appliedScrollKey) || key.isEmpty()?null:screen.optJSONObject("scrollTo");
            appliedScrollKey=key;
            host.getViewTreeObserver().addOnPreDrawListener(new android.view.ViewTreeObserver.OnPreDrawListener(){
                @Override public boolean onPreDraw(){
                    android.view.ViewTreeObserver live=host.getViewTreeObserver();
                    if(live.isAlive()) live.removeOnPreDrawListener(this);
                    if(retired) return true;
                    restoreReadingPlace(place);
                    if(target!=null) revealScrollTarget(target);
                    checkLoadEarlier();
                    return true;
                }
            });
            host.invalidate();
        }
        /**
         * Runs when this screen has just been put on display and is attached: it opens at a new
         * ScrollTo, or else at the newest content of an AutoScroll composer, or else where it was.
         */
        void restoreShownState() {
            if(this!=current) return;
            if(hasNewScrollTo()) {
                // The screen names an item to open at: that wins over opening at the newest content.
                didInitialAutoScroll=true;
                composerAutoScrollPending=false;
                releaseComposerSettle();
            } else if(consumeInitialComposerAutoScroll()) {
                scrollContentToBottom();
            } else if(fullBleedHost==null && virtualListHost==null) {
                scroll.scrollTo(0,scrollY);
            }
            restoreFocus();
            settleReadingPlace(null);
        }
        /**
         * Watches scrolling for LoadEarlier while the screen is attached. The listener lives on
         * the window's observer, which a detached view can no longer reach, so it is taken off
         * as the view detaches and put back when it attaches again. It follows the view on
         * display, which is not scroll when the screen is full-bleed or has a composer, and
         * which a refresh can change.
         */
        void watchEarlier() {
            View root=displayRoot();
            if(earlierListener!=null && earlierRoot!=root) unwatchEarlier();
            if(earlierListener!=null || root==null || screen==null || !screen.has("loadEarlier")) return;
            earlierRoot=root;
            earlierListener=()->{ if(!retired && this==current) checkLoadEarlier(); };
            earlierAttach=new View.OnAttachStateChangeListener(){
                @Override public void onViewAttachedToWindow(View v){
                    android.view.ViewTreeObserver observer=v.getViewTreeObserver();
                    if(earlierListener!=null && observer.isAlive()) observer.addOnScrollChangedListener(earlierListener);
                }
                @Override public void onViewDetachedFromWindow(View v){
                    // Still the window's observer here: the view lets go of it after this call.
                    android.view.ViewTreeObserver observer=v.getViewTreeObserver();
                    if(earlierListener!=null && observer.isAlive()) observer.removeOnScrollChangedListener(earlierListener);
                }
            };
            root.addOnAttachStateChangeListener(earlierAttach);
            if(root.isAttachedToWindow()) earlierAttach.onViewAttachedToWindow(root);
        }
        void unwatchEarlier() {
            if(earlierListener==null) return;
            earlierRoot.removeOnAttachStateChangeListener(earlierAttach);
            if(earlierRoot.isAttachedToWindow()) earlierAttach.onViewDetachedFromWindow(earlierRoot);
            earlierListener=null; earlierAttach=null; earlierRoot=null;
        }
        /** Runs LoadEarlier once for each page while the reader is near the top; a refused run may try again after a pause. */
        void checkLoadEarlier() {
            JSONObject hook=screen==null?null:screen.optJSONObject("loadEarlier");
            String page=hook==null?"":hook.optString("page","");
            if(page.isEmpty() || hook.optString("action","").isEmpty() || this!=current || retired) return;
            long now=android.os.SystemClock.uptimeMillis();
            if(page.equals(firedEarlierPage) && (earlierRetryAt==0L || now<earlierRetryAt)) return;
            ScrollView area=activeComposerScrollView();
            if(area==null || !area.isLaidOut() || area.getScrollY()>dp((int)DragBoard.EARLIER_THRESHOLD_DP) || !GofastrActivity.this.canAct(this)) return;
            firedEarlierPage=page; earlierRetryAt=0L;
            Map<String,String> extra=JSON.values(hook.optJSONObject("values"));
            extra.put("earlierPage",page);
            action(this,hook.optString("action",""),extra,()->earlierRetryAt=android.os.SystemClock.uptimeMillis()+2000L);
        }

        void update() {
            ReadingPlace readingPlace=captureReadingPlace();
            if (pipIsolated) restorePictureInPictureHiddenViews();
            revealedRow=null;
            if(progressControl!=null) progressControl.update(screen.optJSONObject("progress"));
            syncSliderInteractivity();
            JSONObject list=screen.optJSONObject("list"),table=screen.optJSONObject("table");
            boolean keepTable=table!=null && list==null && screen.optString("text").isEmpty()
                    && tableView!=null && rows.getChildCount()==1 && rows.getChildAt(0)==tableView.view();
            // Another list host moves the search box to another parent, which takes its focus.
            boolean movesControls=this==current && (virtualListHost!=null)!=(!keepTable && isVirtualListScreen(list));
            if(movesControls) rememberFocus();
            if(virtualListHost!=null && (keepTable || !isVirtualListScreen(list))) teardownVirtualListHost();
            if(list!=null && list.optJSONObject("grid")!=null) {
                Grids.render(gridHost(),rows,list,values,selectionMode,gridState);
                JSONObject paging=list.optJSONObject("paging");
                if(paging!=null && !paging.optString("next").isEmpty())rows.addView(button(paging.optString("label"),"native.paging",v->{if(!interactionsAllowed(this))return;values.put(paging.optString("key"),paging.optString("next"));revision++;refresh(this);}));
            } else {
                gridState.clear();
                if(!keepTable) renderList(list,readingPlace);
            }
            if(table!=null) {
                if(tableView==null) tableView=new Tables(GofastrActivity.this);
                tableView.bind(screen.optString("route"), table, values,
                        ()->this==current && !retired && !busy && !settling && !uncertain && !navigationPending && presentation==null && !services.busy(),
                        destination->navigate(destination),
                        ()->revision++);
                if(tableView.view().getParent()!=rows) {
                    if(tableView.view().getParent()!=null)((ViewGroup)tableView.view().getParent()).removeView(tableView.view());
                    rows.addView(tableView.view(), new LinearLayout.LayoutParams(-1,-2));
                }
            } else {
                tableView=null;
            }
            if(!screen.optString("text").isEmpty()) {TextView body=text(screen.optString("text"),18);body.setTextIsSelectable(true);rows.addView(body);}
            JSONArray rich=screen.optJSONArray("richText");
            if(rich!=null && rich.length()>0) {
                if(richTextView==null) {
                    richTextView=text("",18);
                    richTextView.setAutoLinkMask(0);
                    richTextView.setLinksClickable(false);
                    richTextView.setTextIsSelectable(true);
                    identify(richTextView,RichText.VIEW_ID);
                    int at=content.indexOfChild(media);
                    content.addView(richTextView,at>=0?at:content.getChildCount(),new LinearLayout.LayoutParams(-1,-2));
                }
                richText.bind(richTextView,rich);
            } else if(richTextView!=null) {
                richText.clear(richTextView);
            }
            reconcileComponents();
            JSONObject viewModel=screen.optJSONObject("view");
            if(viewModel!=null) {
                if(viewTree==null) {
                    viewTree=new ViewTree(GofastrActivity.this);
                }
                if (isFullBleedViewOnly(screen)) {
                    if (fullBleedHost == null) {
                        fullBleedHost = new FrameLayout(GofastrActivity.this);
                        identify(fullBleedHost, "native.screen");
                    }
                    if (viewTree.view().getParent() != fullBleedHost) {
                        if (viewTree.view().getParent() instanceof ViewGroup) {
                            ((ViewGroup) viewTree.view().getParent()).removeView(viewTree.view());
                        }
                        fullBleedHost.removeAllViews();
                        fullBleedHost.addView(viewTree.view(), new FrameLayout.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
                    }
                } else {
                    if (fullBleedHost != null) {
                        fullBleedHost.removeAllViews();
                        fullBleedHost = null;
                    }
                    if (viewTree.view().getParent() != content) {
                        if (viewTree.view().getParent() instanceof ViewGroup) {
                            ((ViewGroup) viewTree.view().getParent()).removeView(viewTree.view());
                        }
                        int at=content.indexOfChild(media);
                        content.addView(viewTree.view(), at>=0?at:content.getChildCount(), new LinearLayout.LayoutParams(-1,-2));
                    }
                }
                viewTree.bind(screen,
                    (act, extra) -> { if(this==current) viewAction(this, act, extra); },
                    dest -> { if(this==current) navigate(dest); },
                    compId -> {
                        ComponentSlot slot=components.get(compId);
                        return slot==null?null:slot.component.view();
                    });
            } else if(viewTree!=null) {
                viewTree.clear();
                if (viewTree.view().getParent() instanceof ViewGroup) {
                    ((ViewGroup) viewTree.view().getParent()).removeView(viewTree.view());
                }
                fullBleedHost = null;
                viewTree=null;
            }
            syncComposerBar(screen.optJSONObject("composer"));
            syncPictureInPictureLayout();
            if (this == current) {
                syncDisplayRoot(this);
                if (movesControls) restoreFocus();
            }
            if (shouldAutoScrollOnRefresh(screen.optJSONObject("composer"))) {
                scrollContentToBottom();
            }
            if(editor!=null && editor.optBoolean("restored")) { JSONObject form=screen.optJSONObject("form"),draft=form==null?null:form.optJSONObject("draft");if(draft!=null)status(draft.optString("restored")); }
            settleReadingPlace(readingPlace);
        }
        boolean consumeInitialComposerAutoScroll() {
            JSONObject composer = screen == null ? null : screen.optJSONObject("composer");
            if (!didInitialAutoScroll && composer != null && composer.optBoolean("autoScroll", false)) {
                didInitialAutoScroll = true;
                return true;
            }
            return false;
        }
        ScrollView activeComposerScrollView() {
            ScrollView outer = (fullBleedHost == null && virtualListHost == null) ? scroll : null;
            ScrollView inner = viewTree == null ? null : viewTree.primaryVerticalScrollView();
            if (inner == null || outer == null) return inner != null ? inner : outer;
            View innerChild = inner.getChildAt(0), outerChild = outer.getChildAt(0);
            int innerContent = innerChild == null ? 0 : innerChild.getBottom() + inner.getPaddingBottom();
            int outerContent = outerChild == null ? 0 : outerChild.getBottom() + outer.getPaddingBottom();
            return composerPrefersInnerScroll(innerContent, inner.getHeight(), outerContent, outer.getHeight()) ? inner : outer;
        }
        void detachComposerScrollListener() {
            if (composerScrollObserved != null && composerScrollLayoutListener != null) {
                composerScrollObserved.removeOnLayoutChangeListener(composerScrollLayoutListener);
            }
            composerScrollObserved = null;
            composerScrollLayoutListener = null;
        }
        void observeComposerScrollLayout() {
            ScrollView target = activeComposerScrollView();
            if (target == composerScrollObserved) return;
            detachComposerScrollListener();
            if (target == null) return;
            composerScrollObserved = target;
            composerScrollLayoutListener = (v, left, top, right, bottom, oldLeft, oldTop, oldRight, oldBottom) -> {
                if (retired || composerBar == null || composerBar.getVisibility() != View.VISIBLE) return;
                int oldHeight = oldBottom - oldTop;
                int newHeight = bottom - top;
                if (oldHeight <= 0 || newHeight <= 0 || newHeight >= oldHeight) return;
                View child = target.getChildAt(0);
                if (child == null) return;
                JSONObject composer = screen == null ? null : screen.optJSONObject("composer");
                if (composerShouldPinOnViewportShrink(composer, child.getBottom(), oldHeight, newHeight, target.getPaddingBottom(), target.getScrollY(), dp(64))) {
                    target.post(() -> {
                        if (!retired && target.getChildCount() > 0) {
                            View c = target.getChildAt(0);
                            if (c != null) {
                                target.scrollTo(0, composerPinnedScrollY(c.getBottom(), target.getHeight(), target.getPaddingBottom()));
                            }
                        }
                    });
                }
            };
            target.addOnLayoutChangeListener(composerScrollLayoutListener);
        }
        boolean isScrollNearBottom() {
            ScrollView target = activeComposerScrollView();
            if (target == null) return false;
            View child = target.getChildAt(0);
            if (child == null) return true;
            return composerIsNearBottom(child.getBottom(), target.getHeight(), target.getPaddingBottom(), target.getScrollY(), dp(80));
        }
        boolean shouldAutoScrollOnRefresh(JSONObject composer) {
            if (composer == null || !composer.optBoolean("autoScroll", false)) {
                composerAutoScrollPending = false;
                return false;
            }
            if (this != current && !didInitialAutoScroll) return false;
            if (hasNewScrollTo()) {
                // The screen names an item to open at: that wins over opening at the newest content.
                didInitialAutoScroll = true;
                composerAutoScrollPending = false;
                releaseComposerSettle();
                return false;
            }
            boolean pending = composerAutoScrollPending;
            boolean should = composerShouldAutoScrollOnRefresh(composer, didInitialAutoScroll, pending, isScrollNearBottom());
            if (should) {
                composerAutoScrollPending = false;
                didInitialAutoScroll = true;
            }
            return should;
        }
        void scrollContentToBottom() {
            ScrollView target = activeComposerScrollView();
            if (target == null) return;
            settleComposerScroll(target);
            target.post(() -> pinComposerScroll(activeComposerScrollView()));
        }
        void pinComposerScroll(ScrollView target) {
            if (retired || target == null || target.getChildCount() == 0) return;
            View child = target.getChildAt(0);
            if (child == null) return;
            target.scrollTo(0, composerPinnedScrollY(child.getBottom(), target.getHeight(), target.getPaddingBottom()));
            if (composerSettleListener != null) {
                composerSettlePinned = target;
                composerSettleY = target.getScrollY();
            }
        }
        void settleComposerScroll(ScrollView target) {
            releaseComposerSettle();
            composerSettlePinned = target;
            composerSettleUntil = android.os.SystemClock.uptimeMillis() + COMPOSER_SETTLE_MS;
            composerSettleY = target.getScrollY();
            composerSettleListener = (v, left, top, right, bottom, oldLeft, oldTop, oldRight, oldBottom) -> {
                ScrollView pinned = composerSettlePinned;
                if (retired || pinned == null
                        || !composerHoldsBottom(android.os.SystemClock.uptimeMillis(), composerSettleUntil, pinned.getScrollY(), composerSettleY, dp(2))) {
                    releaseComposerSettle();
                    return;
                }
                observeComposerScrollLayout();
                pinComposerScroll(activeComposerScrollView());
            };
            ScrollView inner = viewTree == null ? null : viewTree.primaryVerticalScrollView();
            for (ScrollView candidate : new ScrollView[]{target, (fullBleedHost == null && virtualListHost == null) ? scroll : null, inner}) {
                if (candidate == null) continue;
                for (View watched : new View[]{candidate, candidate.getChildAt(0)}) {
                    if (watched == null || composerSettleViews.contains(watched)) continue;
                    watched.addOnLayoutChangeListener(composerSettleListener);
                    composerSettleViews.add(watched);
                }
            }
        }
        void releaseComposerSettle() {
            if (composerSettleListener != null) {
                for (View watched : composerSettleViews) watched.removeOnLayoutChangeListener(composerSettleListener);
            }
            composerSettleViews.clear();
            composerSettlePinned = null;
            composerSettleListener = null;
        }
        void refreshComposerTheme() {
            if (composerCard != null && composerCardMode) {
                composerCard.setBackground(appearance.shape(appearance.surface(), 22, appearance.border()));
            }
            if (composerHeaderTree != null) {
                composerHeaderTree.refreshTheme();
            }
            if (composerTriggerTray != null) {
                composerTriggerTray.setBackground(appearance.shape(appearance.surface(), 16, appearance.border()));
            }
            if (composerInput != null) {
                composerInput.setTextColor(ink());
                composerInput.setHintTextColor(muted());
                if (!composerCardMode) {
                    appearance.apply(composerInput, Appearance.Tone.INPUT);
                } else {
                    composerInput.setBackground(null);
                }
            }
            updateComposerSendState();
        }
        private String composerSerializedInput() {
            if (composerInput == null || composerInput.getText() == null) return "";
            return composerSerializeEditable(composerInput.getText());
        }
        void updateComposerSendState() {
            if (composerInput == null || composerSend == null) return;
            JSONObject composer = screen == null ? null : screen.optJSONObject("composer");
            boolean disabled = composer == null || composer.optBoolean("disabled", false);
            composerInput.setEnabled(!disabled && !composerSending);
            if (composerHeaderContainer != null) {
                composerHeaderContainer.setAlpha(disabled ? 0.5f : 1.0f);
            }
            String currentText = composerSerializedInput();
            boolean canSend = canSendComposer(composer, currentText);
            composerSend.setEnabled(canSend);
            if (composerCardMode) {
                int bgColor = canSend ? accent() : appearance.subtle();
                composerSend.setBackground(appearance.ripple(bgColor, 18, 0));
                composerSend.setTextColor(canSend ? appearance.onAccent() : muted());
                composerSend.setAlpha(canSend ? 1.0f : 0.6f);
            } else {
                composerSend.setAlpha(canSend ? 1.0f : 0.45f);
            }
            for (int i = 0; i < composerActionModels.size() && i < composerActionViews.size(); i++) {
                JSONObject act = composerActionModels.get(i);
                View btn = composerActionViews.get(i);
                boolean enabled = composerActionCanRun(composer, act, canAct(this), composerSending);
                btn.setEnabled(enabled);
                btn.setAlpha(enabled ? 1.0f : 0.42f);
                if (btn instanceof ImageButton) {
                    String iconName = composerAccessoryIconName(act.optString("icon", ""));
                    ((ImageButton) btn).setImageDrawable(appearance.icon(iconName, enabled ? muted() : appearance.border(), 18));
                } else if (btn instanceof Button) {
                    ((Button) btn).setTextColor(enabled ? muted() : appearance.border());
                }
            }
        }
        void performComposerAction(JSONObject actionModel, View anchor) {
            JSONObject composer = screen == null ? null : screen.optJSONObject("composer");
            if (!composerActionCanRun(composer, actionModel, canAct(this), composerSending)) return;
            JSONArray menu = actionModel.optJSONArray("menu");
            if (menu != null && menu.length() > 0) {
                android.widget.PopupMenu popup = new android.widget.PopupMenu(GofastrActivity.this, anchor != null ? anchor : composerBar);
                for (int i = 0; i < menu.length(); i++) {
                    JSONObject item = menu.optJSONObject(i);
                    if (item == null) continue;
                    android.view.MenuItem mi = popup.getMenu().add(android.view.Menu.NONE, i, i, item.optString("label", ""));
                    mi.setEnabled(!item.optBoolean("disabled", false));
                }
                popup.setOnMenuItemClickListener(mi -> {
                    JSONObject item = menu.optJSONObject(mi.getItemId());
                    if (item == null || item.optBoolean("disabled", false)) return true;
                    String prefix = item.optString("activateTrigger", "");
                    if (!prefix.isEmpty()) {
                        activateComposerTrigger(prefix);
                        return true;
                    }
                    String itemAction = item.optString("action", "");
                    if (!itemAction.isEmpty() && canAct(this)) {
                        action(this, itemAction, JSON.values(item.optJSONObject("values")));
                    }
                    return true;
                });
                popup.show();
                return;
            }
            String triggerPrefix = actionModel.optString("activateTrigger", "");
            if (!triggerPrefix.isEmpty()) {
                activateComposerTrigger(triggerPrefix);
                return;
            }
            if (actionModel.optJSONObject("dictate") != null) {
                status("Use your keyboard microphone for voice dictation.");
                return;
            }
            action(this, actionModel.optString("id", ""), null);
        }
        void activateComposerTrigger(String prefix) {
            if (composerInput == null || prefix == null || prefix.isEmpty()) return;
            JSONObject composer = screen == null ? null : screen.optJSONObject("composer");
            if (composer == null || composer.optBoolean("disabled", false)) return;
            composerDismissedTriggerKey = "";
            composerInput.requestFocus();
            Editable editable = composerInput.getText();
            if (editable == null) return;
            int cursor = Math.max(0, Math.min(composerInput.getSelectionStart(), editable.length()));
            boolean needLead = cursor > 0 && !composerIsWhitespace(editable.charAt(cursor - 1));
            String ins = (needLead ? " " : "") + prefix;
            composerUpdatingInput = true;
            editable.insert(cursor, ins);
            composerInput.setSelection(Math.min(cursor + ins.length(), editable.length()));
            composerUpdatingInput = false;
            composerChanged();
            updateComposerSendState();
            evaluateComposerTriggers(true);
        }
        void insertIntoComposer(JSONObject insert) {
            if (insert == null || composerInput == null) return;
            String text = insert.optString("text", "");
            if (text.trim().isEmpty()) return;
            dismissComposerTriggerUI(false);
            Editable editable = composerInput.getText();
            if (editable == null) return;
            int previousLength = editable.length();
            int cursor = Math.max(0, Math.min(composerInput.getSelectionStart(), editable.length()));
            boolean needLead = cursor > 0 && !composerIsWhitespace(editable.charAt(cursor - 1));
            boolean needTrail = cursor >= editable.length() || !composerIsWhitespace(editable.charAt(cursor));
            String tokenLabel = insert.optString("tokenLabel", "").trim();
            composerUpdatingInput = true;
            if (!tokenLabel.isEmpty()) {
                String wire = text.endsWith(" ") ? text.substring(0, text.length() - 1) : text;
                int tint = parseComposerTint(insert.optString("tint", ""));
                int bg = Color.argb(46, Color.red(tint), Color.green(tint), Color.blue(tint));
                android.text.SpannableStringBuilder sb = new android.text.SpannableStringBuilder();
                if (needLead) sb.append(" ");
                int tStart = sb.length();
                sb.append(tokenLabel);
                sb.setSpan(new ComposerTokenSpan(tokenLabel, wire, tint, bg, dp(6), dp(8)),
                        tStart, sb.length(), android.text.Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
                if (needTrail) sb.append(" ");
                editable.insert(cursor, sb);
                composerInput.setSelection(Math.min(cursor + sb.length(), editable.length()));
            } else {
                String ins = (needLead ? " " : "") + text;
                editable.insert(cursor, ins);
                composerInput.setSelection(Math.min(cursor + ins.length(), editable.length()));
            }
            composerUpdatingInput = false;
            if (editable.length() != previousLength) composerChanged();
            updateComposerSendState();
        }
        void syncComposerEdit(JSONObject composer) {
            String wanted = composerEditID(composer);
            if (!composerEdits.follow(wanted, composerInput == null ? null : composerField)) return;
            android.text.SpannableStringBuilder content = new android.text.SpannableStringBuilder();
            JSONArray parts = composer.optJSONObject("edit").optJSONArray("content");
            for (int i = 0; parts != null && i < parts.length(); i++) {
                JSONObject part = parts.optJSONObject(i);
                if (part == null) continue;
                String text = part.optString("text", ""), label = part.optString("tokenLabel", "").trim();
                if (label.isEmpty()) {
                    content.append(composerMultilineMode ? text : text.replace('\n', ' '));
                    continue;
                }
                int tint = parseComposerTint(part.optString("tint", ""));
                int start = content.length();
                content.append(label);
                content.setSpan(new ComposerTokenSpan(label, text, tint, Color.argb(46, Color.red(tint), Color.green(tint), Color.blue(tint)), dp(6), dp(8)),
                        start, content.length(), android.text.Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
            }
            setComposerText(content);
            EditText input = composerInput;
            input.post(() -> {
                if (input != composerInput || !wanted.equals(composerEdits.editing()) || !input.isEnabled() || this != current) return;
                input.requestFocus();
                android.view.inputmethod.InputMethodManager keyboard = (android.view.inputmethod.InputMethodManager) getSystemService(INPUT_METHOD_SERVICE);
                if (keyboard != null) keyboard.showSoftInput(input, android.view.inputmethod.InputMethodManager.SHOW_IMPLICIT);
            });
        }
        private void setComposerText(CharSequence text) {
            if (composerInput == null) return;
            dismissComposerTriggerUI(false);
            android.text.InputFilter[] filters = composerInput.getFilters();
            composerUpdatingInput = true;
            // Loading a validated edit or restoring a draft must preserve its text and spans.
            composerInput.setFilters(new android.text.InputFilter[0]);
            try {
                composerInput.setText(text);
                composerInput.setSelection(composerInput.getText() == null ? 0 : composerInput.getText().length());
            } finally {
                composerInput.setFilters(filters);
                composerUpdatingInput = false;
            }
            updateComposerSendState();
        }
        // An empty edit can still have another draft set aside behind it.
        boolean hasComposerDraft() {
            CharSequence text = composerInput == null ? null : composerInput.getText();
            return composerSending || composerEdits.hasEdit() || (text != null && text.length() != 0)
                    || (continuation != null && continuation.composerEdit != null);
        }
        // Check at delivery, before a full open can replace the old instance.
        boolean canRefreshComposer(JSONObject updated) {
            if (updated == null) { status("The screen could not refresh. Your text is still here."); return false; }
            if (sameComposerDraft(screen, updated) || !hasComposerDraft()) return true;
            status(COMPOSER_CHANGED);
            return false;
        }
        boolean resetComposerDraft(JSONObject composer) {
            String key = composerDraftKey(composer);
            if (!key.equals(composerKey)) {
                composerKey = key;
                composerGeneration++;
                composerRevision++;
            } else if (composer != null) return false;
            composerEdits.reset();
            composerInput = null;
            composerSending = false;
            composerDismissedTriggerKey = composerLastActionTriggerKey = composerLastQueryKey = "";
            return true;
        }
        private boolean canSendComposer(JSONObject composer, String raw) {
            return composerCanSubmit(composer, raw, canAct(this), composerSending)
                    && composerKey.equals(composerDraftKey(composer))
                    && !alreadySaved(composer.optString("action"), Collections.singletonMap("_gfw_composer_edit", composerEdits.editing()));
        }
        void submitComposer() {
            JSONObject composer = screen == null ? null : screen.optJSONObject("composer");
            String raw = composerSerializedInput();
            if (!canSendComposer(composer, raw)) return;
            dismissComposerTriggerUI(false);
            runWithFlushedComponents(this, composer.optString("action"), this::submitComposerNow);
        }
        private void submitComposerNow() {
            JSONObject composer = screen == null ? null : screen.optJSONObject("composer");
            String raw = composerSerializedInput();
            if (!canSendComposer(composer, raw)) return;
            final String sentEdit = composerEdits.editing();
            final long sentRevision = composerRevision;
            final long sentGeneration = composerGeneration;
            composerSending = true;
            updateComposerSendState();
            // Keep the text until complete confirms the send: a handler
            // validation error must leave the message for the user to fix.
            mutate(this, "action", JSON.object("action", composer.optString("action")),
                    composerActionValues(composer, raw, sentEdit),
                    null,
                    () -> {
                        if (sentGeneration != composerGeneration) return;
                        composerSending = false;
                        updateComposerSendState();
                    },
                    null, null,
                    () -> {
                        if (sentGeneration != composerGeneration) return;
                        composerSending = false;
                        if (composerRevision != sentRevision) {
                            updateComposerSendState();
                            return;
                        }
                        composerEdits.sent(sentEdit, composerField);
                        composerActiveTrigger = null;
                        composerDismissedTriggerKey = "";
                        composerLastActionTriggerKey = "";
                        composerLastQueryKey = "";
                        JSONObject currentComposer = screen == null ? null : screen.optJSONObject("composer");
                        if (composerSendScrolls(sentEdit, currentComposer)) {
                            composerAutoScrollPending = true;
                        }
                        updateComposerSendState();
                    });
        }
        void syncComposerBar(JSONObject composer) {
            View primary = virtualListHost != null ? virtualListHost : (fullBleedHost != null ? fullBleedHost : scroll);
            if (resetComposerDraft(composer)) {
                composerAutoScrollPending = false;
                dismissComposerTriggerUI(false);
                detachComposerScrollListener();
                releaseComposerSettle();
                if (composerHeaderTree != null) {
                    composerHeaderTree.clear();
                    composerHeaderTree = null;
                }
                if (composerHost != null) {
                    composerHost.removeAllViews();
                    composerHost = null;
                    composerBar = null;
                    composerCard = null;
                    composerHeaderContainer = null;
                    composerTriggerTray = null;
                    composerTriggerList = null;
                    composerTriggerHeader = null;
                    composerAccessoryRow = null;
                    composerLeadingRow = null;
                    composerTrailingRow = null;
                    composerDivider = null;
                    composerSend = null;
                    composerActionModels.clear();
                    composerActionViews.clear();
                    composerActionsSignature = "";
                    composerCardMode = false;
                    composerMultilineMode = false;
                }
                if (composer == null) return;
            }
            boolean wantCard = composerUsesCardLayout(composer);
            boolean wantMultiline = composerIsMultiline(composer);
            android.text.SpannableStringBuilder preservedDraft = null;
            int preservedSelection = -1;
            if (composerHost != null && (composerCardMode != wantCard || composerMultilineMode != wantMultiline)) {
                if (composerInput != null && composerInput.getText() != null) {
                    preservedDraft = new android.text.SpannableStringBuilder(composerInput.getText());
                    preservedSelection = composerInput.getSelectionStart();
                }
                if (composerHeaderTree != null && composerHeaderTree.view().getParent() instanceof ViewGroup) {
                    ((ViewGroup) composerHeaderTree.view().getParent()).removeView(composerHeaderTree.view());
                }
                composerHost.removeAllViews();
                composerHost = null;
                composerBar = null;
                composerCard = null;
                composerHeaderContainer = null;
                composerTriggerTray = null;
                composerTriggerList = null;
                composerTriggerHeader = null;
                composerAccessoryRow = null;
                composerLeadingRow = null;
                composerTrailingRow = null;
                composerDivider = null;
                composerInput = null;
                composerSend = null;
                composerActionModels.clear();
                composerActionViews.clear();
                composerActionsSignature = "";
            }
            if (composerHost == null) {
                composerCardMode = wantCard;
                composerMultilineMode = wantMultiline;
                composerHost = column();
                composerBar = column();
                composerBar.setBackgroundColor(background());

                composerTriggerTray = column();
                composerTriggerTray.setBackground(appearance.shape(appearance.surface(), 16, appearance.border()));
                composerTriggerTray.setVisibility(View.GONE);
                identify(composerTriggerTray, "native.composer.trigger.popover");
                composerTriggerHeader = text("", 12);
                appearance.apply(composerTriggerHeader, Appearance.Tone.SECONDARY);
                composerTriggerHeader.setPadding(dp(12), dp(8), dp(12), dp(4));
                composerTriggerHeader.setVisibility(View.GONE);
                composerTriggerTray.addView(composerTriggerHeader, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                ScrollView trayScroll = new ScrollView(GofastrActivity.this);
                composerTriggerList = column();
                trayScroll.addView(composerTriggerList, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                composerTriggerTray.addView(trayScroll, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                LinearLayout.LayoutParams trayLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
                trayLp.setMargins(dp(12), dp(6), dp(12), dp(4));
                composerBar.addView(composerTriggerTray, trayLp);

                composerDivider = new View(GofastrActivity.this);
                composerDivider.setBackgroundColor(appearance.border());
                composerBar.addView(composerDivider, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, Math.max(1, dp(1))));
                composerInput = new EditText(GofastrActivity.this);
                composerInput.setTextSize(16);
                composerInput.setTextColor(ink());
                composerInput.setHintTextColor(muted());
                if (wantMultiline) {
                    composerInput.setSingleLine(false);
                    composerInput.setMinLines(1);
                    composerInput.setMaxLines(5);
                    composerInput.setHorizontallyScrolling(false);
                    composerInput.setGravity(Gravity.TOP | Gravity.START);
                    composerInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_CAP_SENTENCES | InputType.TYPE_TEXT_FLAG_MULTI_LINE);
                    composerInput.setImeOptions(android.view.inputmethod.EditorInfo.IME_ACTION_NONE);
                } else {
                    composerInput.setSingleLine(true);
                    composerInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_CAP_SENTENCES);
                    composerInput.setImeOptions(android.view.inputmethod.EditorInfo.IME_ACTION_SEND);
                }
                if (screen.has("protection")) {
                    composerInput.setInputType(composerInput.getInputType() | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
                    composerInput.setSaveEnabled(false);
                    if (android.os.Build.VERSION.SDK_INT >= 26) {
                        composerInput.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS);
                        composerInput.setImeOptions(composerInput.getImeOptions() | android.view.inputmethod.EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);
                    }
                }
                identify(composerInput, "native.composer.input");
                if (preservedDraft != null && preservedDraft.length() > 0) {
                    composerUpdatingInput = true;
                    composerInput.setText(preservedDraft);
                    if (preservedSelection >= 0 && preservedSelection <= preservedDraft.length()) {
                        composerInput.setSelection(preservedSelection);
                    }
                    composerUpdatingInput = false;
                }
                composerInput.addTextChangedListener(new TextWatcher() {
                    @Override public void beforeTextChanged(CharSequence s, int start, int count, int after) {}
                    @Override public void onTextChanged(CharSequence s, int start, int before, int count) {}
                    @Override public void afterTextChanged(Editable e) {
                        if (!composerChanged()) return;
                        // Atomic deletion of any partially edited inline token span.
                        if (e != null) {
                            ComposerTokenSpan[] spans = e.getSpans(0, e.length(), ComposerTokenSpan.class);
                            for (ComposerTokenSpan span : spans) {
                                int s = e.getSpanStart(span);
                                int end = e.getSpanEnd(span);
                                if (s >= 0 && end >= s && (end - s) != span.displayLength) {
                                    composerUpdatingInput = true;
                                    e.removeSpan(span);
                                    if (end > s) e.delete(s, end);
                                    composerUpdatingInput = false;
                                }
                            }
                        }
                        updateComposerSendState();
                        evaluateComposerTriggers(true);
                    }
                });
                composerInput.setOnEditorActionListener((v, actionId, event) -> {
                    if (composerEditorActionSubmits(actionId, android.view.inputmethod.EditorInfo.IME_ACTION_SEND,
                            event != null && event.getKeyCode() == android.view.KeyEvent.KEYCODE_ENTER
                                && event.getAction() == android.view.KeyEvent.ACTION_DOWN,
                            composerIsMultiline(screen == null ? null : screen.optJSONObject("composer")))) {
                        submitComposer();
                        return true;
                    }
                    return false;
                });
                composerInput.setOnKeyListener((v, keyCode, event) -> {
                    if (event != null && event.getAction() == android.view.KeyEvent.ACTION_DOWN
                            && keyCode == android.view.KeyEvent.KEYCODE_ESCAPE
                            && composerTriggerTray != null && composerTriggerTray.getVisibility() == View.VISIBLE) {
                        dismissComposerTriggerUI(true);
                        return true;
                    }
                    if (composerMultilineMode && event != null
                            && event.getAction() == android.view.KeyEvent.ACTION_DOWN
                            && keyCode == android.view.KeyEvent.KEYCODE_ENTER
                            && (event.isCtrlPressed() || event.isMetaPressed())) {
                        submitComposer();
                        return true;
                    }
                    return false;
                });
                composerSend = button(composerSendLabel(composer), "native.composer.send", v -> submitComposer());
                if (wantCard) {
                    composerCard = column();
                    composerCard.setBackground(appearance.shape(appearance.surface(), 22, appearance.border()));
                    composerCard.setPadding(dp(12), dp(8), dp(10), dp(8));

                    composerHeaderContainer = column();
                    composerHeaderContainer.setVisibility(View.GONE);
                    LinearLayout.LayoutParams headerLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
                    headerLp.bottomMargin = dp(4);
                    composerCard.addView(composerHeaderContainer, headerLp);

                    composerInput.setBackground(null);
                    composerInput.setPadding(dp(4), dp(6), dp(4), dp(6));
                    composerCard.addView(composerInput, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

                    composerAccessoryRow = row();
                    composerAccessoryRow.setGravity(Gravity.CENTER_VERTICAL);
                    composerLeadingRow = row();
                    composerLeadingRow.setGravity(Gravity.CENTER_VERTICAL);
                    composerTrailingRow = row();
                    composerTrailingRow.setGravity(Gravity.CENTER_VERTICAL);
                    composerAccessoryRow.addView(composerLeadingRow, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                    composerAccessoryRow.addView(new View(GofastrActivity.this), new LinearLayout.LayoutParams(0, 1, 1f));
                    composerAccessoryRow.addView(composerTrailingRow, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                    LinearLayout.LayoutParams railLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
                    railLp.topMargin = dp(4);
                    composerCard.addView(composerAccessoryRow, railLp);

                    composerSend.setAllCaps(false);
                    composerSend.setTextSize(16);
                    composerSend.setMinWidth(0);
                    composerSend.setMinimumWidth(0);
                    composerSend.setMinHeight(0);
                    composerSend.setMinimumHeight(0);
                    composerSend.setPadding(0, 0, 0, 0);
                    composerSend.setGravity(Gravity.CENTER);
                    composerSend.setText("\u2191");

                    LinearLayout.LayoutParams cardLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
                    cardLp.setMargins(dp(12), dp(8), dp(12), dp(8));
                    composerBar.addView(composerCard, cardLp);
                } else {
                    LinearLayout row = row();
                    row.setPadding(dp(12), dp(8), dp(12), dp(8));
                    appearance.apply(composerInput, Appearance.Tone.INPUT);
                    composerInput.setPadding(dp(14), dp(10), dp(14), dp(10));
                    LinearLayout.LayoutParams inputLayout = new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
                    inputLayout.rightMargin = dp(8);
                    row.addView(composerInput, inputLayout);
                    appearance.apply(composerSend, Appearance.Tone.PRIMARY);
                    composerSend.setPadding(dp(16), dp(10), dp(16), dp(10));
                    row.addView(composerSend, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                    composerBar.addView(row, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                }
            }
            syncComposerEdit(composer);
            if (composerCardMode && composerHeaderContainer != null) {
                JSONObject headerNode = composer.optJSONObject("header");
                if (headerNode != null) {
                    if (composerHeaderTree == null) {
                        composerHeaderTree = new ViewTree(GofastrActivity.this);
                        identify(composerHeaderTree.view(), "native.composer.header");
                    }
                    if (composerHeaderTree.view().getParent() != composerHeaderContainer) {
                        if (composerHeaderTree.view().getParent() instanceof ViewGroup) {
                            ((ViewGroup) composerHeaderTree.view().getParent()).removeView(composerHeaderTree.view());
                        }
                        composerHeaderContainer.removeAllViews();
                        composerHeaderContainer.addView(composerHeaderTree.view(), new LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                    }
                    composerHeaderTree.bindNode(headerNode, screen == null ? null : screen.optJSONObject("theme"),
                            (act, extra) -> {
                                JSONObject cur = screen == null ? null : screen.optJSONObject("composer");
                                if (this == current && !composerSending && cur != null && !cur.optBoolean("disabled", false)) {
                                    viewAction(this, act, extra);
                                } else if (composerHeaderTree != null) {
                                    Object sentInput = composerHeaderTree.dispatchedTextInput();
                                    if (sentInput != null) composerHeaderTree.textInputRejected(sentInput);
                                }
                            },
                            dest -> {
                                JSONObject cur = screen == null ? null : screen.optJSONObject("composer");
                                if (this == current && !composerSending && cur != null && !cur.optBoolean("disabled", false)) {
                                    navigate(dest);
                                }
                            },
                            compId -> {
                                ComponentSlot slot = components.get(compId);
                                return slot == null ? null : slot.component.view();
                            });
                    // The tree paints the page background. The header sits on the composer card.
                    composerHeaderTree.view().setBackground(null);
                    composerHeaderContainer.setVisibility(View.VISIBLE);
                } else {
                    if (composerHeaderTree != null) {
                        composerHeaderTree.clear();
                    }
                    composerHeaderContainer.setVisibility(View.GONE);
                }
            }
            if (composerCardMode && composerLeadingRow != null && composerTrailingRow != null) {
                JSONArray leading = composer.optJSONArray("leadingActions");
                JSONArray trailing = composer.optJSONArray("trailingActions");
                String sig = (leading == null ? "[]" : leading.toString()) + "|" + (trailing == null ? "[]" : trailing.toString());
                if (!sig.equals(composerActionsSignature)) {
                    composerActionsSignature = sig;
                    composerLeadingRow.removeAllViews();
                    composerTrailingRow.removeAllViews();
                    composerActionModels.clear();
                    composerActionViews.clear();
                    if (leading != null) {
                        for (int i = 0; i < leading.length(); i++) {
                            JSONObject act = leading.optJSONObject(i);
                            if (act == null) continue;
                            View btn = buildComposerAccessoryButton(act);
                            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                                    act.optString("icon", "").isEmpty() ? ViewGroup.LayoutParams.WRAP_CONTENT : dp(36), dp(36));
                            if (i > 0) lp.leftMargin = dp(4);
                            composerLeadingRow.addView(btn, lp);
                            composerActionModels.add(act);
                            composerActionViews.add(btn);
                        }
                    }
                    if (trailing != null) {
                        for (int i = 0; i < trailing.length(); i++) {
                            JSONObject act = trailing.optJSONObject(i);
                            if (act == null) continue;
                            View btn = buildComposerAccessoryButton(act);
                            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                                    act.optString("icon", "").isEmpty() ? ViewGroup.LayoutParams.WRAP_CONTENT : dp(36), dp(36));
                            lp.rightMargin = dp(6);
                            composerTrailingRow.addView(btn, lp);
                            composerActionModels.add(act);
                            composerActionViews.add(btn);
                        }
                    }
                    if (composerSend.getParent() instanceof ViewGroup) {
                        ((ViewGroup) composerSend.getParent()).removeView(composerSend);
                    }
                    composerTrailingRow.addView(composerSend, new LinearLayout.LayoutParams(dp(36), dp(36)));
                }
            }
            if (primary != null && (composerHost.getChildCount() != 2 || composerHost.getChildAt(0) != primary || composerHost.getChildAt(1) != composerBar)) {
                composerHost.removeAllViews();
                if (primary.getParent() instanceof ViewGroup) ((ViewGroup) primary.getParent()).removeView(primary);
                if (composerBar.getParent() instanceof ViewGroup) ((ViewGroup) composerBar.getParent()).removeView(composerBar);
                composerHost.addView(primary, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));
                composerHost.addView(composerBar, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            }
            observeComposerScrollLayout();
            String placeholder = composer.optString("placeholder", "");
            composerInput.setHint(placeholder);
            composerInput.setContentDescription(composerInputDescription(composer));
            int maxLength = composerMaxLength(composer);
            composerInput.setFilters(new android.text.InputFilter[]{(source, start, end, dest, first, last) -> {
                if (start == end) return null;
                android.text.SpannableStringBuilder preview = new android.text.SpannableStringBuilder(dest);
                preview.replace(first, last, source, start, end);
                // Count what will be sent to Go. A token's label can be longer than its wire text.
                return composerAllowsTextChange(composerSerializeEditable(dest), composerSerializeEditable(preview), maxLength)
                        ? null : dest.subSequence(first, last);
            }});
            String sendLabel = composerSendLabel(composer);
            if (!composerCardMode) {
                composerSend.setText(sendLabel);
            }
            composerSend.setContentDescription(sendLabel);
            composerBar.setVisibility(inPictureInPictureMode ? View.GONE : View.VISIBLE);
            updateComposerSendState();
            evaluateComposerTriggers(false);
            if (composerTriggerSheetRefresh != null) {
                composerTriggerSheetRefresh.run();
            }
        }
        private int parseComposerTint(String hex) {
            if (hex != null && hex.length() == 7 && hex.charAt(0) == '#') {
                try { return Color.parseColor(hex); } catch (IllegalArgumentException ignored) {}
            }
            return accent();
        }
        private void dismissComposerTriggerUI(boolean rememberDismissed) {
            if (rememberDismissed && composerActiveTrigger != null) {
                composerDismissedTriggerKey = composerActiveTrigger.prefix + "@" + composerActiveTrigger.start;
            }
            composerActiveTrigger = null;
            if (composerTriggerQueryTask != null) {
                main.removeCallbacks(composerTriggerQueryTask);
                composerTriggerQueryTask = null;
            }
            if (composerTriggerTray != null) composerTriggerTray.setVisibility(View.GONE);
            if (composerTriggerDialog != null) {
                composerTriggerDialog.dismiss();
                composerTriggerDialog = null;
                composerTriggerSheetRefresh = null;
            }
        }
        private void scheduleComposerTriggerQuery(JSONObject trigger, String query) {
            if (trigger == null || composerSending) return;
            String queryAction = trigger.optString("queryAction", "");
            if (queryAction.isEmpty()) return;
            String prefix = trigger.optString("prefix", "");
            String key = prefix + "\0" + (query == null ? "" : query);
            if (key.equals(composerLastQueryKey)) return;
            if (composerTriggerQueryTask != null) main.removeCallbacks(composerTriggerQueryTask);
            composerTriggerQueryTask = () -> {
                composerTriggerQueryTask = null;
                if (retired || this != current || composerSending) return;
                composerLastQueryKey = key;
                action(this, queryAction, composerTriggerQueryValues(prefix, query));
            };
            main.postDelayed(composerTriggerQueryTask, 180);
        }
        private void evaluateComposerTriggers(boolean allowSideEffects) {
            JSONObject composer = screen == null ? null : screen.optJSONObject("composer");
            if (composer == null || composer.optBoolean("disabled", false) || composerSending || composerInput == null) {
                if (composerTriggerTray != null) composerTriggerTray.setVisibility(View.GONE);
                composerActiveTrigger = null;
                return;
            }
            Editable editable = composerInput.getText();
            String text = editable == null ? "" : editable.toString();
            int cursor = Math.max(0, composerInput.getSelectionStart());
            List<int[]> tokenBounds = composerTokenBounds(editable);
            ComposerTriggerMatch match = composerDetectTrigger(composer, text, cursor, tokenBounds);
            if (match == null) {
                composerActiveTrigger = null;
                composerDismissedTriggerKey = "";
                composerLastActionTriggerKey = "";
                composerLastQueryKey = "";
                if (composerTriggerQueryTask != null) {
                    main.removeCallbacks(composerTriggerQueryTask);
                    composerTriggerQueryTask = null;
                }
                if (composerTriggerTray != null) composerTriggerTray.setVisibility(View.GONE);
                return;
            }
            String spanKey = match.prefix + "@" + match.start;
            if (spanKey.equals(composerDismissedTriggerKey)) {
                composerActiveTrigger = null;
                if (composerTriggerTray != null) composerTriggerTray.setVisibility(View.GONE);
                return;
            }
            composerActiveTrigger = match;
            String presentation = composerTriggerPresentation(match.trigger);
            if ("action".equals(presentation)) {
                if (composerTriggerTray != null) composerTriggerTray.setVisibility(View.GONE);
                if (!allowSideEffects || !canAct(this) || spanKey.equals(composerLastActionTriggerKey)) return;
                String act = match.trigger.optString("action", "");
                if (act.isEmpty()) return;
                composerLastActionTriggerKey = spanKey;
                composerUpdatingInput = true;
                if (editable != null && match.start >= 0 && match.end <= editable.length()) {
                    editable.delete(match.start, match.end);
                }
                composerUpdatingInput = false;
                composerActiveTrigger = null;
                updateComposerSendState();
                action(this, act, Collections.singletonMap("trigger", match.prefix));
            } else if ("sheet".equals(presentation)) {
                if (composerTriggerTray != null) composerTriggerTray.setVisibility(View.GONE);
                if (allowSideEffects && composerTriggerDialog == null) {
                    showComposerTriggerSheet(match);
                    scheduleComposerTriggerQuery(match.trigger, match.query);
                }
            } else {
                List<JSONObject> items = composerFilterTriggerItems(match.trigger, match.query);
                renderComposerTriggerPopover(match, items);
                if (allowSideEffects) {
                    scheduleComposerTriggerQuery(match.trigger, match.query);
                }
            }
        }
        private View buildComposerTriggerRow(JSONObject item, Runnable onClick) {
            LinearLayout itemRow = row();
            itemRow.setGravity(Gravity.CENTER_VERTICAL);
            itemRow.setPadding(dp(12), dp(9), dp(12), dp(9));
            itemRow.setBackground(appearance.ripple(Color.TRANSPARENT, 10, 0));
            identify(itemRow, "native.composer.trigger.item." + item.optString("id", ""));
            int tintColor = parseComposerTint(item.optString("tint", ""));
            String icon = composerAccessoryIconName(item.optString("icon", ""));
            if (!icon.isEmpty()) {
                ImageView iv = new ImageView(GofastrActivity.this);
                iv.setImageDrawable(appearance.icon(icon, tintColor, 18));
                LinearLayout.LayoutParams ilp = new LinearLayout.LayoutParams(dp(20), dp(20));
                ilp.rightMargin = dp(10);
                itemRow.addView(iv, ilp);
            }
            LinearLayout copy = column();
            TextView lbl = text(item.optString("label", ""), 15);
            lbl.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
            copy.addView(lbl);
            String sub = item.optString("subtitle", "");
            if (!sub.isEmpty()) {
                TextView subView = text(sub, 12);
                appearance.apply(subView, Appearance.Tone.SECONDARY);
                copy.addView(subView);
            }
            itemRow.addView(copy, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
            String badge = item.optString("badge", "");
            if (!badge.isEmpty()) {
                TextView badgeView = text(badge, 12);
                badgeView.setTextColor(tintColor);
                int bgTint = Color.argb(42, Color.red(tintColor), Color.green(tintColor), Color.blue(tintColor));
                badgeView.setBackground(appearance.shape(bgTint, 8, 0));
                badgeView.setPadding(dp(7), dp(2), dp(7), dp(2));
                LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
                blp.leftMargin = dp(8);
                itemRow.addView(badgeView, blp);
            }
            itemRow.setOnClickListener(v -> onClick.run());
            return itemRow;
        }
        private void renderComposerTriggerPopover(ComposerTriggerMatch match, List<JSONObject> items) {
            if (composerTriggerTray == null || composerTriggerList == null) return;
            if (items.isEmpty()) {
                composerTriggerTray.setVisibility(View.GONE);
                return;
            }
            String label = match.trigger.optString("label", "");
            if (composerTriggerHeader != null) {
                if (!label.isEmpty()) {
                    composerTriggerHeader.setText(label);
                    composerTriggerHeader.setVisibility(View.VISIBLE);
                } else {
                    composerTriggerHeader.setVisibility(View.GONE);
                }
            }
            composerTriggerList.removeAllViews();
            int limit = Math.min(items.size(), 6);
            for (int i = 0; i < limit; i++) {
                JSONObject item = items.get(i);
                composerTriggerList.addView(buildComposerTriggerRow(item, () -> selectComposerTriggerItem(item, match)),
                        new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            }
            composerTriggerTray.setVisibility(View.VISIBLE);
        }
        private void showComposerTriggerSheet(ComposerTriggerMatch initialMatch) {
            if (retired || composerTriggerDialog != null) return;
            Dialog dialog = new Dialog(GofastrActivity.this);
            composerTriggerDialog = dialog;
            dialog.setOnDismissListener(d -> {
                if (composerTriggerDialog == dialog) {
                    composerTriggerDialog = null;
                    composerTriggerSheetRefresh = null;
                }
            });
            dialog.requestWindowFeature(Window.FEATURE_NO_TITLE);
            LinearLayout sheet = column();
            sheet.setPadding(dp(16), dp(14), dp(16), dp(16));
            sheet.setBackground(appearance.shape(background(), 18, 0));
            identify(sheet, "native.composer.trigger.sheet");

            LinearLayout top = row();
            String title = initialMatch.trigger.optString("label", "");
            if (title.isEmpty()) title = initialMatch.prefix;
            TextView heading = text(title, 18);
            heading.setTypeface(Typeface.create("sans-serif", Typeface.BOLD));
            top.addView(heading, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
            Button cancel = button("Cancel", "native.composer.trigger.sheet.cancel", v -> {
                dismissComposerTriggerUI(true);
            });
            top.addView(cancel);
            sheet.addView(top, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

            EditText search = new EditText(GofastrActivity.this);
            search.setSingleLine(true);
            search.setTextSize(16);
            search.setHint("Search…");
            search.setText(initialMatch.query);
            search.setSelection(search.getText().length());
            search.setPadding(dp(12), dp(10), dp(12), dp(10));
            appearance.apply(search, Appearance.Tone.INPUT);
            identify(search, "native.composer.trigger.sheet.search");
            LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            slp.topMargin = dp(10);
            slp.bottomMargin = dp(8);
            sheet.addView(search, slp);

            ScrollView scroller = new ScrollView(GofastrActivity.this);
            LinearLayout listBox = column();
            scroller.addView(listBox, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            sheet.addView(scroller, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

            Runnable rebuild = () -> {
                if (retired) return;
                JSONObject currentComposer = screen == null ? null : screen.optJSONObject("composer");
                JSONObject latestTrigger = initialMatch.trigger;
                if (currentComposer != null) {
                    JSONArray arr = currentComposer.optJSONArray("triggers");
                    if (arr != null) {
                        for (int i = 0; i < arr.length(); i++) {
                            JSONObject cand = arr.optJSONObject(i);
                            if (cand != null && initialMatch.prefix.equals(cand.optString("prefix", ""))) {
                                latestTrigger = cand;
                                break;
                            }
                        }
                    }
                }
                String q = search.getText() == null ? "" : search.getText().toString();
                List<JSONObject> filtered = composerFilterTriggerItems(latestTrigger, q);
                listBox.removeAllViews();
                for (JSONObject item : filtered) {
                    listBox.addView(buildComposerTriggerRow(item, () -> {
                        dialog.dismiss();
                        selectComposerTriggerItem(item, initialMatch);
                    }), new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                }
            };
            composerTriggerSheetRefresh = rebuild;
            search.addTextChangedListener(watcher(q -> {
                rebuild.run();
                scheduleComposerTriggerQuery(initialMatch.trigger, q);
            }));
            rebuild.run();

            dialog.setContentView(sheet);
            Window win = dialog.getWindow();
            if (win != null) {
                win.setBackgroundDrawable(new ColorDrawable(Color.TRANSPARENT));
                win.setLayout(ViewGroup.LayoutParams.MATCH_PARENT, Math.min(dp(520), getResources().getDisplayMetrics().heightPixels * 3 / 4));
            }
            dialog.show();
        }
        private void selectComposerTriggerItem(JSONObject item, ComposerTriggerMatch match) {
            if (item == null || match == null || composerInput == null) return;
            dismissComposerTriggerUI(false);
            composerDismissedTriggerKey = "";
            composerLastQueryKey = "";
            Editable editable = composerInput.getText();
            if (editable == null) return;
            int start = Math.max(0, Math.min(match.start, editable.length()));
            int end = Math.max(start, Math.min(match.end, editable.length()));
            boolean nextIsWs = end < editable.length() && composerIsWhitespace(editable.charAt(end));
            String insertText = item.optString("insertText", "");
            String tokenLabel = item.optString("tokenLabel", "");
            composerUpdatingInput = true;
            if (!insertText.isEmpty()) {
                if (!tokenLabel.isEmpty()) {
                    boolean endsWithSpace = insertText.endsWith(" ");
                    String wire = endsWithSpace ? insertText.substring(0, insertText.length() - 1) : insertText;
                    int tint = parseComposerTint(item.optString("tint", ""));
                    int bg = Color.argb(46, Color.red(tint), Color.green(tint), Color.blue(tint));
                    android.text.SpannableStringBuilder tokenText = new android.text.SpannableStringBuilder(tokenLabel);
                    tokenText.setSpan(new ComposerTokenSpan(tokenLabel, wire, tint, bg, dp(6), dp(8)),
                            0, tokenLabel.length(), android.text.Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
                    if (endsWithSpace || (!insertText.endsWith("\n") && !nextIsWs)) {
                        tokenText.append(" ");
                    }
                    editable.replace(start, end, tokenText);
                    composerInput.setSelection(Math.min(start + tokenText.length(), editable.length()));
                } else {
                    editable.replace(start, end, insertText);
                    composerInput.setSelection(Math.min(start + insertText.length(), editable.length()));
                }
            } else {
                editable.delete(start, end);
                composerInput.setSelection(Math.min(start, editable.length()));
            }
            composerUpdatingInput = false;
            composerChanged();
            updateComposerSendState();
            String itemAction = item.optString("action", "");
            if (!itemAction.isEmpty() && canAct(this)) {
                action(this, itemAction, composerTriggerItemActionValues(match.prefix, item));
            }
        }
        private View buildComposerAccessoryButton(JSONObject act) {
            String id = act.optString("id", "");
            String label = act.optString("label", "");
            String icon = composerAccessoryIconName(act.optString("icon", ""));
            View btn;
            if (!icon.isEmpty()) {
                ImageButton ib = new ImageButton(GofastrActivity.this);
                ib.setScaleType(ImageView.ScaleType.CENTER);
                ib.setBackground(appearance.ripple(Color.TRANSPARENT, 18, 0));
                ib.setImageDrawable(appearance.icon(icon, muted(), 18));
                ib.setContentDescription(label);
                ib.setOnClickListener(v -> performComposerAction(act, v));
                btn = ib;
            } else {
                Button b = new Button(GofastrActivity.this);
                b.setAllCaps(false);
                b.setText(label);
                b.setTextSize(14);
                b.setTextColor(muted());
                b.setBackground(appearance.ripple(Color.TRANSPARENT, 18, 0));
                b.setPadding(dp(10), 0, dp(10), 0);
                b.setMinWidth(0);
                b.setMinimumWidth(0);
                b.setMinHeight(0);
                b.setMinimumHeight(0);
                b.setContentDescription(label);
                b.setOnClickListener(v -> performComposerAction(act, v));
                btn = b;
            }
            identify(btn, "native.composer.action." + id);
            return btn;
        }
        private boolean componentsVisible;
        void reconcileComponents() {
            try {
                JSONArray images=JSON.array(screen,"images"),files=JSON.array(screen,"attachments");JSONObject preview=screen.optJSONObject("filePreview");
                if(images.length()+files.length()>0 || preview!=null){Map<String,String> routes=new LinkedHashMap<>();for(int i=0;i<images.length();i++)routes.put("image."+i,images.optJSONObject(i).optString("destination"));for(int i=0;i<files.length();i++)routes.put("file."+i,files.optJSONObject(i).optString("destination"));JSONObject payload=JSON.object("images",images,"attachments",files);if(preview!=null)put(payload,"preview",preview);Consumer<String> emit=key->{String route=routes.getOrDefault(key,"");if(!route.isEmpty() && this==current)navigate(route);};if(legacy==null){legacy=new MediaContent(GofastrActivity.this,payload,emit);media.addView(legacy.view(),0);}else legacy.update(payload,emit);}
                else if(legacy!=null){legacy.dispose();media.removeView(legacy.view());legacy=null;}
            }catch(Exception e){failure("The media preview could not be displayed.",e);}
            JSONObject videoModel=screen.optJSONObject("video");
            if(videoModel!=null) {
                try {
                    if(video==null) {
                        video=new VideoPlayer(GofastrActivity.this,new java.io.File(getFilesDir(),"app"),main,videoModel,null,videoPipHost);
                        media.addView(video.view(),legacy==null?0:1);
                        if(componentsVisible)video.resume();
                    }else {
                        video.update(videoModel);
                    }
                }catch(Exception e){failure("The video player could not be displayed.",e);}
            }else if(video!=null){video.release();media.removeView(video.view());video=null;}
            Set<String> retained=new HashSet<>();JSONArray models=JSON.array(screen,"components");
            for(int i=0;i<models.length();i++) {
                JSONObject model=models.optJSONObject(i);String id=model.optString("id"),name=model.optString("name");retained.add(id);
                try {
                    ComponentSlot previous=components.get(id);
                    Object generation=new Object();
                    JSONObject routes=model.optJSONObject("destinations");
                    JSONObject componentActions=model.optJSONObject("actions");
                    Consumer<String> emit=key->{
                        ComponentSlot active=components.get(id);
                        if(!componentsVisible || !foreground || this!=current || active==null || active.generation!=generation)return;
                        if(!isSafeComponentToken(key))return;
                        String act=componentActionTarget(componentActions,key);
                        if(!act.isEmpty()){
                            runWithFlushedComponents(this, act, () -> {
                                if(screen!=null && screen.has("view")) viewAction(this,act,null);
                                else action(this,act,null);
                            });
                            return;
                        }
                        String route=componentDestinationTarget(routes,key);
                        if(!route.isEmpty())navigate(route);
                    };
                    if(previous==null || !previous.name.equals(name)) {
                        if(previous!=null){components.remove(id);previous.component.dispose();View pv=previous.component.view();if(pv.getParent() instanceof ViewGroup)((ViewGroup)pv.getParent()).removeView(pv);}
                        Extensions.Factory factory=Extensions.get(name);if(!(factory instanceof Extensions.ComponentFactory))throw new IllegalStateException("No compiled component adapter");
                        Extensions.Component component=((Extensions.ComponentFactory)factory).mount(GofastrActivity.this,new JSONObject(model.optString("payload")),emit);
                        components.put(id,new ComponentSlot(name,component,generation));
                        (componentGroup!=null?componentGroup:media).addView(component.view());
                        if(componentsVisible)component.resume();
                    }else {
                        previous.generation=generation;
                        previous.component.update(new JSONObject(model.optString("payload")),emit);
                    }
                } catch(Exception e) { failure("The attachment preview could not be displayed.",e); }
            }
            Iterator<Map.Entry<String,ComponentSlot>> iterator=components.entrySet().iterator();
            while(iterator.hasNext()){Map.Entry<String,ComponentSlot> e=iterator.next();if(!retained.contains(e.getKey())){ComponentSlot removed=e.getValue();iterator.remove();removed.component.dispose();View rv=removed.component.view();if(rv.getParent() instanceof ViewGroup)((ViewGroup)rv.getParent()).removeView(rv);else media.removeView(rv);}}
        }
        void resumeComponents() {
            if(componentsVisible)return;
            componentsVisible=true;
            if(video!=null)video.resume();
            for(ComponentSlot slot:components.values())slot.component.resume();
        }
        void suspend() { suspend(shouldPreserveVideoForPictureInPicture(this)); }
        void suspend(boolean keepVideoForPip) { componentsVisible=false;for(FormControls.SecureTextControl secure:secureControls.values())secure.remask();if(revealedRow!=null)revealedRow.close();if(legacy!=null)legacy.suspend();if(video!=null && !keepVideoForPip)video.suspend();for(ComponentSlot s:components.values())s.component.suspend(); }
        void dispose() { detachComposerScrollListener(); releaseComposerSettle(); dismissComposerTriggerUI(false); unwatchEarlier(); if(composerHeaderTree!=null){composerHeaderTree.clear();composerHeaderTree=null;} savedActions.clear(); queuedViewActions.clear(); gridState.clear();keepAwake.release(this);services.ownerLost(this);componentsVisible=false;for(FormControls.SecureTextControl secure:secureControls.values())secure.clear();secureValues.clear();secureRevisions.clear();if(composerInput!=null)composerInput.setText("");composerSending=false;composerAutoScrollPending=false;composerCardMode=false;composerMultilineMode=false;composerActionModels.clear();composerActionViews.clear();composerActionsSignature="";composerHost=null;composerBar=null;composerCard=null;composerHeaderContainer=null;composerTriggerTray=null;composerTriggerList=null;composerTriggerHeader=null;composerAccessoryRow=null;composerLeadingRow=null;composerTrailingRow=null;composerDivider=null;composerInput=null;composerSend=null;main.removeCallbacks(checkpointTask);if(searchTask!=null)main.removeCallbacks(searchTask);if(routeDialog!=null){routeDialog.dismiss();routeDialog=null;}if(comboboxDialog!=null){comboboxDialog.dismiss();comboboxDialog=null;}if(viewTree!=null){viewTree.clear();viewTree=null;}if(legacy!=null)legacy.dispose();if(video!=null){video.release();video=null;}if(pipIsolated)exitPictureInPictureLayout(null);for(ComponentSlot s:components.values())s.component.dispose();components.clear(); }
    }
    private static final class ComposerTokenSpan extends android.text.style.ReplacementSpan {
        final String label;
        final String wireText;
        final int displayLength;
        final int fgColor;
        final int bgColor;
        final float padH;
        final float radius;
        ComposerTokenSpan(String label, String wireText, int fgColor, int bgColor, float padH, float radius) {
            this.label = label;
            this.wireText = wireText;
            this.displayLength = label.length();
            this.fgColor = fgColor;
            this.bgColor = bgColor;
            this.padH = padH;
            this.radius = radius;
        }
        @Override public int getSize(android.graphics.Paint paint, CharSequence text, int start, int end, android.graphics.Paint.FontMetricsInt fm) {
            boolean prevFakeBold = paint.isFakeBoldText();
            paint.setFakeBoldText(true);
            int width = Math.round(paint.measureText(label) + padH * 2f + 4f);
            paint.setFakeBoldText(prevFakeBold);
            return width;
        }
        @Override public void draw(android.graphics.Canvas canvas, CharSequence text, int start, int end, float x, int top, int y, int bottom, android.graphics.Paint paint) {
            int savedColor = paint.getColor();
            boolean prevFakeBold = paint.isFakeBoldText();
            paint.setFakeBoldText(true);
            float textWidth = paint.measureText(label);
            android.graphics.Paint.FontMetrics fm = paint.getFontMetrics();
            float rectTop = y + fm.ascent - 2f;
            float rectBottom = y + fm.descent + 2f;
            android.graphics.RectF rect = new android.graphics.RectF(x + 2f, rectTop, x + 2f + textWidth + padH * 2f, rectBottom);
            paint.setColor(bgColor);
            canvas.drawRoundRect(rect, radius, radius, paint);
            paint.setColor(fgColor);
            canvas.drawText(label, x + 2f + padH, y, paint);
            paint.setColor(savedColor);
            paint.setFakeBoldText(prevFakeBold);
        }
    }
    private static List<int[]> composerTokenBounds(CharSequence text) {
        if (!(text instanceof android.text.Spanned)) return Collections.emptyList();
        android.text.Spanned spanned = (android.text.Spanned) text;
        ComposerTokenSpan[] spans = spanned.getSpans(0, spanned.length(), ComposerTokenSpan.class);
        if (spans == null || spans.length == 0) return Collections.emptyList();
        List<int[]> bounds = new ArrayList<>(spans.length);
        for (ComposerTokenSpan span : spans) {
            int s = spanned.getSpanStart(span);
            int e = spanned.getSpanEnd(span);
            if (s >= 0 && e > s) bounds.add(new int[]{s, e});
        }
        return bounds;
    }
    private static String composerSerializeEditable(CharSequence text) {
        if (text == null) return "";
        if (!(text instanceof android.text.Spanned)) return text.toString();
        android.text.Spanned spanned = (android.text.Spanned) text;
        ComposerTokenSpan[] spans = spanned.getSpans(0, spanned.length(), ComposerTokenSpan.class);
        if (spans == null || spans.length == 0) return text.toString();
        List<int[]> bounds = new ArrayList<>(spans.length);
        List<String> wires = new ArrayList<>(spans.length);
        for (ComposerTokenSpan span : spans) {
            int s = spanned.getSpanStart(span);
            int e = spanned.getSpanEnd(span);
            if (s >= 0 && e > s) {
                bounds.add(new int[]{s, e});
                wires.add(span.wireText);
            }
        }
        return composerSerializeTokenizedText(text.toString(), bounds, wires);
    }
    private static class ComponentSlot {
        final String name;
        final Extensions.Component component;
        Object generation;
        ComponentSlot(String name,Extensions.Component component,Object generation){this.name=name;this.component=component;this.generation=generation;}
    }
    String optionLabel(JSONObject field,String value) { JSONArray options=JSON.array(field,"options");for(int i=0;i<options.length();i++){JSONObject o=options.optJSONObject(i);if(o.optString("value").equals(value))return o.optString("label");}return value; }
    static TextWatcher watcher(Consumer<String> changed) { return new TextWatcher(){public void beforeTextChanged(CharSequence s,int start,int count,int after){} public void onTextChanged(CharSequence s,int start,int before,int count){changed.accept(s.toString());}public void afterTextChanged(Editable e){}}; }
    public int dp(int size){return Math.round(size*getResources().getDisplayMetrics().density);}
    public boolean dark(){return (getResources().getConfiguration().uiMode&Configuration.UI_MODE_NIGHT_MASK)==Configuration.UI_MODE_NIGHT_YES;}
    public int ink(){return effectiveDark()?0xffeeeae3:0xff24231f;}
    public int muted(){return effectiveDark()?0xffa8a49c:0xff69665f;}
    public int background(){
        int fallback = effectiveDark() ? 0xff1b1a17 : 0xfff7f5ef;
        return themeBackgroundColor(activeTheme(), fallback);
    }
    public int accent(){
        JSONObject theme = activeTheme();
        if (theme != null) {
            String hex = theme.optString("accentHex", "");
            if (!hex.isEmpty()) return ViewTree.parseColorHex(hex, effectiveDark()?0xffffcc68:0xff925500);
        }
        return effectiveDark()?0xffffcc68:0xff925500;
    }
    public LinearLayout column(){LinearLayout v=new LinearLayout(this);v.setOrientation(LinearLayout.VERTICAL);return v;}
    public LinearLayout row(){LinearLayout v=new LinearLayout(this);v.setOrientation(LinearLayout.HORIZONTAL);v.setGravity(Gravity.CENTER_VERTICAL);return v;}
    public TextView text(String text,int size){TextView v=new TextView(this);v.setText(text);v.setTextSize(size);appearance.typography(v,Appearance.Tone.BODY);v.setPadding(dp(4),dp(6),dp(4),dp(6));return v;}
    public Button button(String label,String id,View.OnClickListener listener){Button b=new Button(this,null,android.R.attr.borderlessButtonStyle);b.setText(label);b.setAllCaps(false);b.setTextSize(14);b.setMinWidth(0);b.setMinimumWidth(0);b.setPadding(dp(12),dp(8),dp(12),dp(8));b.setMinHeight(dp(48));appearance.apply(b,Appearance.Tone.ACTION);b.setOnClickListener(listener);identify(b,id);return b;}
    Button iconButton(String label,String icon,String id,View.OnClickListener listener){Button b=button("",id,listener);b.setContentDescription(label);b.setCompoundDrawables(appearance.icon(icon,accent(),24),null,null,null);b.setPadding(dp(12),dp(12),dp(12),dp(12));return b;}

    /** Overflow menu of row/toolbar actions. Item enablement is sampled when the menu opens; dispatch re-checks frame state. */
    void showActionMenu(View anchor,List<JSONObject> actions,Map<String,String> extra,BooleanSupplier enabled,Consumer<JSONObject> run){
        PopupMenu menu=new PopupMenu(this,anchor);
        for(int i=0;i<actions.size();i++) {
            JSONObject action = actions.get(i);
            menu.getMenu().add(0,i,0,action.optString("label")).setEnabled(enabled.getAsBoolean()
                    && current != null && !current.alreadySaved(action.optString("id"), extra));
        }
        menu.setOnMenuItemClickListener(entry->{run.accept(actions.get(entry.getItemId())); return true;});
        menu.show();
    }
    TextView sectionLabel(String label){TextView v=text(label,13);appearance.typography(v,Appearance.Tone.SECTION);v.setPadding(dp(4),dp(16),dp(4),dp(8));return v;}
    void disclosure(Button button,String label,boolean expanded){button.setCompoundDrawables(null,null,appearance.icon(expanded?"down":"chevron",muted(),16),null);button.setCompoundDrawablePadding(dp(8));button.setContentDescription(label+", "+(expanded?"expanded":"collapsed"));}
    /** Names a field for tests and tells accessibility services about its error. */
    static void identify(View view,String id,TextView error){ view.setTag(id); view.setAccessibilityDelegate(new View.AccessibilityDelegate(){@Override public void onInitializeAccessibilityNodeInfo(View host,AccessibilityNodeInfo info){super.onInitializeAccessibilityNodeInfo(host,info);info.setViewIdResourceName(id);boolean invalid=error.length()>0;info.setContentInvalid(invalid);info.setError(invalid?error.getText():null);}}); }
    public static void identify(View view,String id){ view.setTag(id); view.setAccessibilityDelegate(new View.AccessibilityDelegate(){@Override public void onInitializeAccessibilityNodeInfo(View host,AccessibilityNodeInfo info){super.onInitializeAccessibilityNodeInfo(host,info);info.setViewIdResourceName(id);}}); }
    public boolean canUseCamera(){return cameraEnabled();}
    public boolean canUseMicrophone(){return microphoneEnabled();}
    public Services deviceServices(){return services;}
    @Override public Activity activity(){return this;}
    @Override public void execute(Runnable work){workers.execute(work);}
    @Override public void post(Runnable work){main.post(work);}
    @Override public void postDelayed(Runnable work,long delayMillis){main.postDelayed(work,delayMillis);}
    @Override public void removeCallbacks(Runnable work){main.removeCallbacks(work);}
    @Override public void choose(Intent intent,Consumer<android.net.Uri> picked){services.choose(intent,picked);}
    @Override public void capturePhoto(Consumer<android.net.Uri> captured){services.capture(captured);}
    @Override public void releaseCapture(){services.releaseCapture();}
    @Override public byte[] readBounded(java.io.InputStream input,int maxBytes) throws java.io.IOException{return Services.read(input,maxBytes);}
    @Override public JSONObject document(String name,String mediaType,byte[] bytes){return Services.document(name,mediaType,bytes);}
    @Override public void identifyView(View view,String id){identify(view,id);}
    @Override public boolean isPermissionGranted(String permission){return checkSelfPermission(permission)==android.content.pm.PackageManager.PERMISSION_GRANTED;}
    @Override public void launchForResult(Intent intent,java.util.function.BiConsumer<Integer,Intent> callback){services.launchForResult(intent,callback);}
    /** Largest extension event payload, matching extension.MaxServiceResult in Go. */
    static final int MAX_EXTENSION_EVENT_BYTES=64*1024;
    /** Sends a compiled extension's event to Go over the app event connection. Any thread; best effort. */
    @Override public void emitExtensionEvent(String extensionName,JSONObject payload){
        if(extensionName==null || extensionName.isEmpty() || extensionName.length()>85 || payload==null)return;
        String text=payload.toString();
        if(text.getBytes(java.nio.charset.StandardCharsets.UTF_8).length>MAX_EXTENSION_EVENT_BYTES)return;
        main.post(()->{
            if(!started || destroyed || !eventSource)return;
            String eventConnection=connection;
            eventControl.execute(()->{
                try{command(JSON.object("kind","extension-event","connection",eventConnection,"extensionEvent",JSON.object("name",extensionName,"payload",text)));}
                catch(Exception ignored){
                    // Delivery is best effort; never retry or log payloads.
                }
            });
        });
    }
    @Override public void startActivityForResult(Intent intent, int requestCode) {
        super.startActivityForResult(intent, requestCode);
        expectSystemResult(requestCode, false);
    }
    @Override protected void onActivityResult(int requestCode,int resultCode,Intent data) {
        super.onActivityResult(requestCode,resultCode,data);
        receivedSystemResult(requestCode, false);
        services.activityResult(requestCode,resultCode,data);
    }
    /** Static, because Android gives the answer to the activity that replaced the one that asked. Main thread only. */
    private static final Map<Integer,Consumer<Map<String,Boolean>>> extensionPermissions=new HashMap<>();
    private static int nextExtensionPermission=0x4700;
    private boolean stepPermissionPrompted;
    private Consumer<Boolean> pendingStepPermission;
    private void requestStepPermission(Consumer<Boolean> done){
        if(!stepsEnabled() || !MotionSensors.requiresStepPermission()){done.accept(true);return;}
        if(MotionSensors.hasStepPermission(this)){stepPermissionPrompted=false;done.accept(true);return;}
        if(stepPermissionPrompted || !foreground || destroyed){done.accept(false);return;}
        stepPermissionPrompted=true;
        pendingStepPermission=done;
        requestPermissions(new String[]{MotionSensors.ACTIVITY_RECOGNITION_PERMISSION},MotionSensors.STEP_PERMISSION_REQUEST);
    }
    /** Asks for runtime permissions for a compiled extension, after an explicit user action. Grants arrive on main. */
    @Override public void requestExtensionPermissions(String[] names,Consumer<Map<String,Boolean>> done){
        Map<String,Boolean> granted=new LinkedHashMap<>();List<String> missing=new ArrayList<>();
        for(String name:names){boolean has=android.os.Build.VERSION.SDK_INT<23 || checkSelfPermission(name)==android.content.pm.PackageManager.PERMISSION_GRANTED;granted.put(name,has);if(!has)missing.add(name);}
        if(missing.isEmpty() || destroyed){done.accept(granted);return;}
        int code=nextExtensionPermission++;if(nextExtensionPermission>0x47ff)nextExtensionPermission=0x4700;
        extensionPermissions.put(code,results->{granted.putAll(results);done.accept(granted);});
        expectSystemResult(code, true);
        requestPermissions(missing.toArray(new String[0]),code);
    }
    @Override public void onRequestPermissionsResult(int requestCode,String[] permissions,int[] results){
        super.onRequestPermissionsResult(requestCode,permissions,results);
        if(requestCode==MotionSensors.STEP_PERMISSION_REQUEST){
            Consumer<Boolean> stepCallback=pendingStepPermission;
            pendingStepPermission=null;
            boolean granted=results.length>0 && results[0]==android.content.pm.PackageManager.PERMISSION_GRANTED
                    && MotionSensors.hasStepPermission(this);
            if(granted)stepPermissionPrompted=false;
            if(stepCallback!=null)stepCallback.accept(granted);
            return;
        }
        Consumer<Map<String,Boolean>> extension=extensionPermissions.remove(requestCode);
        if (extension != null) receivedSystemResult(requestCode, true);
        if(extension!=null){Map<String,Boolean> granted=new LinkedHashMap<>();for(int i=0;i<permissions.length;i++)granted.put(permissions[i],i<results.length && results[i]==android.content.pm.PackageManager.PERMISSION_GRANTED);extension.accept(granted);return;}
        services.permissionsResult(requestCode,results);
    }
}
