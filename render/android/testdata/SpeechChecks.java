package dev.gofastr.nativeui;

import java.util.*;
import java.util.concurrent.Executor;
import java.util.function.*;

public final class SpeechChecks {
    static final GofastrActivity host = new GofastrActivity();
    static final Speech speech = new Speech(host);
    static JSONObject result;

    static void run(String operation, String policy) {
        result = null;
        SpeechRecognizer.opened.clear();
        SpeechRecognizer.listened.clear();
        TextToSpeech.spoken.clear();
        JSONObject request = JSON.object("operation", operation, "language", "en-US");
        if (!policy.isEmpty()) request.put("policy", policy);
        if (operation.equals("speak")) request.put("text", "private");
        speech.run(request, outcome -> { assert result == null; result = outcome; });
        while (!host.queue.isEmpty()) host.queue.remove().run();
    }

    static void check(String operation, String policy, String route) {
        run(operation, policy);
        List<String> calls = operation.equals("speak") ? TextToSpeech.spoken : SpeechRecognizer.listened;
        if (route.equals("unsupported")) {
            assert calls.isEmpty() && result.optString("status").equals("unsupported");
        } else {
            assert calls.equals(List.of(route)) : calls;
            speech.cancel();
            assert result.optString("status").equals("cancelled");
        }
        if (policy.equals("requireOnDevice")) assert !SpeechRecognizer.opened.contains("default");
    }

    static JSONObject status(String operation) {
        run(operation, "");
        assert result.get("status").equals("completed");
        assert TextToSpeech.spoken.isEmpty() && SpeechRecognizer.listened.isEmpty();
        return (JSONObject)result.get("speechCapabilities");
    }

    public static void main(String[] args) {
        for (String operation : List.of("speak", "recognize")) {
            check(operation, "", "default");
            check(operation, "default", "default");
            check(operation, "preferOnDevice", "local");
            check(operation, "requireOnDevice", "local");
            check(operation, "invalid", "unsupported");
        }
        run("recognize", "preferOnDevice");
        SpeechRecognizer.callback.onError(SpeechRecognizer.ERROR_LANGUAGE_UNAVAILABLE);
        assert SpeechRecognizer.listened.equals(List.of("local")) && SpeechRecognizer.opened.equals(List.of("local"));
        speech.cancel();
        run("speak", "requireOnDevice");
        TextToSpeech.listener.onError(TextToSpeech.utterance, TextToSpeech.ERROR_NOT_INSTALLED_YET);
        while (!host.queue.isEmpty()) host.queue.remove().run();
        assert result.get("status").equals("unsupported") && TextToSpeech.spoken.equals(List.of("local"));
        JSONObject caps = status("recognition-status");
        assert caps.get("configured").equals(false) && caps.get("microphone").equals("notGranted");
        assert caps.get("provider").equals("SpeechRecognizer.onDevice");
        assert caps.get("providerAvailable").equals(true) && caps.get("onDevice").equals("available");
        assert caps.get("language").equals("available") && caps.get("installedOnDeviceLanguages").equals(List.of("en-US"));
        host.configured = true;
        host.granted = true;
        RecognitionSupport.installed = List.of("en-GB");
        caps = status("recognition-status");
        assert caps.get("configured").equals(true) && caps.get("microphone").equals("granted");
        assert caps.get("language").equals("available") && caps.get("onDevice").equals("unavailable");
        check("recognize", "requireOnDevice", "unsupported");
        check("recognize", "preferOnDevice", "default");
        SpeechRecognizer.supportError = SpeechRecognizer.ERROR_LANGUAGE_UNAVAILABLE;
        caps = status("recognition-status");
        assert caps.get("language").equals("available") && caps.get("onDevice").equals("unavailable");
        check("recognize", "requireOnDevice", "unsupported");
        check("recognize", "preferOnDevice", "default");
        SpeechRecognizer.supportError = SpeechRecognizer.ERROR_LANGUAGE_NOT_SUPPORTED;
        caps = status("recognition-status");
        assert caps.get("language").equals("unavailable") && caps.get("onDevice").equals("unavailable");
        SpeechRecognizer.supportError = 0;
        Build.VERSION.SDK_INT = 31;
        assert status("recognition-status").get("onDevice").equals("unknown");
        run("recognize", "requireOnDevice");
        SpeechRecognizer.listener.onError(SpeechRecognizer.ERROR_LANGUAGE_UNAVAILABLE);
        assert result.get("status").equals("unsupported") && SpeechRecognizer.opened.equals(List.of("local"));
        for (int api : List.of(24, 33)) {
            Build.VERSION.SDK_INT = api;
            SpeechRecognizer.localAvailable = false;
            check("recognize", "requireOnDevice", "unsupported");
            check("recognize", "preferOnDevice", "default");
        }
        SpeechRecognizer.localAvailable = true;
        SpeechRecognizer.defer = true;
        run("recognize", "preferOnDevice");
        speech.cancel();
        SpeechRecognizer.callback.onSupportResult(new RecognitionSupport());
        assert SpeechRecognizer.listened.isEmpty() && result.get("status").equals("cancelled");
        caps = status("synthesis-status");
        assert caps.get("microphone").equals("notRequired") && caps.get("onDevice").equals("available");
        TextToSpeech.ignoreSelection = true;
        check("speak", "requireOnDevice", "unsupported");
        TextToSpeech.voices = Set.of(TextToSpeech.network, new Voice("download", Locale.US, false, true),
                new Voice("wrong-region", Locale.UK, false, false));
        caps = status("synthesis-status");
        assert caps.get("language").equals("available") && caps.get("onDevice").equals("unavailable");
        check("speak", "requireOnDevice", "unsupported");
        check("speak", "preferOnDevice", "default");
    }
}

class Build { static class VERSION { static int SDK_INT = 33; } }
class Manifest { static class permission { static final String RECORD_AUDIO = "record"; } }
class PackageManager {
    static final int PERMISSION_GRANTED = 0;
    List<String> queryIntentServices(Intent intent, int flags) { return List.of("tts"); }
}
class Context { PackageManager getPackageManager() { return new PackageManager(); } }
class GofastrActivity extends Context {
    boolean configured, granted;
    boolean canUseMicrophone() { return configured; }
    int checkSelfPermission(String permission) { return granted ? 0 : -1; }
    final Queue<Runnable> queue = new ArrayDeque<>();
    final GofastrActivity main = this;
    boolean post(Runnable task) { return queue.add(task); }
    void postDelayed(Runnable task, long delay) {}
    void removeCallbacks(Runnable task) {}
}
class Intent {
    boolean offline;
    Intent(String action) {}
    Intent putExtra(String key, Object value) { if (key.equals("offline")) offline = (Boolean)value; return this; }
}
class RecognizerIntent {
    static final String ACTION_RECOGNIZE_SPEECH = "recognize", EXTRA_LANGUAGE_MODEL = "model",
        LANGUAGE_MODEL_FREE_FORM = "free", EXTRA_MAX_RESULTS = "max", EXTRA_LANGUAGE = "language", EXTRA_PREFER_OFFLINE = "offline";
}
class Bundle { ArrayList<String> getStringArrayList(String key) { return null; } }
interface RecognitionListener {
    void onResults(Bundle result); void onError(int error); void onReadyForSpeech(Bundle params);
    void onBeginningOfSpeech(); void onRmsChanged(float rms); void onBufferReceived(byte[] data);
    void onEndOfSpeech(); void onPartialResults(Bundle result); void onEvent(int event, Bundle params);
}
interface RecognitionSupportCallback { void onSupportResult(RecognitionSupport result); void onError(int error); }
class RecognitionSupport {
    static List<String> installed = List.of("en-US");
    List<String> getInstalledOnDeviceLanguages() { return installed; }
    List<String> getSupportedOnDeviceLanguages() { return List.of("en-US"); }
    List<String> getPendingOnDeviceLanguages() { return List.of(); }
    List<String> getOnlineLanguages() { return List.of("fr-FR"); }
}
class SpeechRecognizer {
    static final int ERROR_INSUFFICIENT_PERMISSIONS = 1, ERROR_LANGUAGE_NOT_SUPPORTED = 2,
        ERROR_LANGUAGE_UNAVAILABLE = 3, ERROR_NO_MATCH = 4, ERROR_SPEECH_TIMEOUT = 5;
    static final String RESULTS_RECOGNITION = "results";
    static final List<String> opened = new ArrayList<>(), listened = new ArrayList<>();
    static boolean localAvailable = true, defer;
    static int supportError;
    static RecognitionListener listener;
    static RecognitionSupportCallback callback;
    final String route;
    SpeechRecognizer(String route) { this.route = route; opened.add(route); }
    static boolean isRecognitionAvailable(Context host) { return true; }
    static boolean isOnDeviceRecognitionAvailable(Context host) { assert Build.VERSION.SDK_INT >= 31; return localAvailable; }
    static SpeechRecognizer createOnDeviceSpeechRecognizer(Context host) { return new SpeechRecognizer("local"); }
    static SpeechRecognizer createSpeechRecognizer(Context host) { return new SpeechRecognizer("default"); }
    void checkRecognitionSupport(Intent intent, Executor executor, RecognitionSupportCallback completion) {
        assert Build.VERSION.SDK_INT >= 33;
        callback = completion;
        if (supportError != 0) executor.execute(() -> completion.onError(supportError));
        else if (!defer) executor.execute(() -> completion.onSupportResult(new RecognitionSupport()));
    }
    void setRecognitionListener(RecognitionListener value) { listener = value; }
    void startListening(Intent intent) { assert intent.offline == route.equals("local"); listened.add(route); }
    void cancel() {}
    void destroy() {}
}
class Voice {
    final String name;
    final Locale locale;
    final boolean network, missing;
    Voice(String name, Locale locale, boolean network, boolean missing) {
        this.name = name; this.locale = locale; this.network = network; this.missing = missing;
    }
    Locale getLocale() { return locale; }
    String getName() { return name; }
    boolean isNetworkConnectionRequired() { return network; }
    Set<String> getFeatures() { return missing ? Set.of("missing") : Set.of(); }
}
class TextToSpeech {
    static class Engine { static final String INTENT_ACTION_TTS_SERVICE = "tts", KEY_FEATURE_NOT_INSTALLED = "missing"; }
    static final int SUCCESS = 0, QUEUE_FLUSH = 1, ERROR_NOT_INSTALLED_YET = -9;
    static UtteranceProgressListener listener;
    static String utterance;
    static final Voice network = new Voice("default", Locale.US, true, false);
    static Set<Voice> voices = Set.of(network, new Voice("local", Locale.US, false, false));
    static final List<String> spoken = new ArrayList<>();
    static boolean ignoreSelection;
    Voice selected = network;
    TextToSpeech(Context host, IntConsumer callback) { callback.accept(SUCCESS); }
    static int getMaxSpeechInputLength() { return 4000; }
    Set<Voice> getVoices() { return voices; }
    Voice getVoice() { return selected; }
    int setVoice(Voice voice) { if (!ignoreSelection) selected = voice; return SUCCESS; }
    int setLanguage(Locale locale) { selected = network; return SUCCESS; }
    void setAudioAttributes(AudioAttributes attributes) {}
    int setOnUtteranceProgressListener(UtteranceProgressListener value) { listener = value; return SUCCESS; }
    int speak(String text, int mode, Bundle params, String id) { utterance = id; spoken.add(selected.name); return SUCCESS; }
    void stop() {}
    void shutdown() {}
}
interface UtteranceProgressListener { void onStart(String id); void onDone(String id); void onError(String id); void onError(String id, int error); void onStop(String id, boolean interrupted); }
class AudioAttributes {
    static final int USAGE_MEDIA = 1, CONTENT_TYPE_SPEECH = 2;
    static class Builder {
        Builder setUsage(int usage) { return this; }
        Builder setContentType(int type) { return this; }
        AudioAttributes build() { return new AudioAttributes(); }
    }
}
class AlertDialog {
    static class Builder {
        Builder(Context context) {}
        Builder setTitle(String title) { return this; }
        Builder setMessage(String message) { return this; }
        Builder setNegativeButton(String name, BiConsumer<AlertDialog,Integer> action) { return this; }
        Builder setOnCancelListener(Consumer<AlertDialog> action) { return this; }
        AlertDialog show() { return new AlertDialog(); }
    }
    void setMessage(String message) {}
    void dismiss() {}
}
class JSONObject extends HashMap<String,Object> { String optString(String key) { return (String)getOrDefault(key, ""); } }
class JSONArray extends ArrayList<String> { JSONArray(Collection<String> values) { super(values); } }
class JSON {
    static JSONObject object(Object... fields) {
        JSONObject result = new JSONObject();
        for (int index = 0; index < fields.length; index += 2) result.put((String)fields[index], fields[index+1]);
        return result;
    }
}
class Services { static JSONObject outcome(String status, String message) { return JSON.object("status", status, "message", message); } }
