package dev.gofastr.nativeui;

import android.Manifest;
import android.app.AlertDialog;
import android.content.pm.PackageManager;
import android.content.Context;
import android.content.Intent;
import android.media.AudioAttributes;
import android.os.Build;
import android.os.Bundle;
import android.speech.RecognitionListener;
import android.speech.RecognitionSupport;
import android.speech.RecognitionSupportCallback;
import android.speech.RecognizerIntent;
import android.speech.SpeechRecognizer;
import android.speech.tts.TextToSpeech;
import android.speech.tts.UtteranceProgressListener;
import android.speech.tts.Voice;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collection;
import java.util.Collections;
import java.util.Locale;
import java.util.Set;
import java.util.TreeSet;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONObject;

/** Owns one foreground utterance. Platform callbacks from retired sessions are ignored. */
final class Speech {
    private static final int MAX_TEXT_BYTES = 4000;
    private static final String UTTERANCE_ID = "gofastr-speech";
    private static final String REQUIRE = "requireOnDevice", PREFER = "preferOnDevice";
    private final GofastrActivity host;
    private Session active;

    Speech(GofastrActivity host) { this.host = host; }

    static boolean hasLocalRecognizer(Context context) {
        return Build.VERSION.SDK_INT >= 31 && SpeechRecognizer.isOnDeviceRecognitionAvailable(context);
    }

    static boolean canRecognize(Context context, String policy) {
        if (REQUIRE.equals(policy)) return hasLocalRecognizer(context);
        return SpeechRecognizer.isRecognitionAvailable(context) || PREFER.equals(policy) && hasLocalRecognizer(context);
    }

    static boolean canSpeak(Context context) {
        return !context.getPackageManager().queryIntentServices(
            new Intent(TextToSpeech.Engine.INTENT_ACTION_TTS_SERVICE), 0).isEmpty();
    }

    void run(JSONObject request, Consumer<JSONObject> done) {
        Session session = new Session(done, request.optString("policy"));
        active = session;
        try {
            String language = request.optString("language");
            if (!session.policy.isEmpty() && !"default".equals(session.policy) && !session.localRequested()) {
                session.finish("unsupported", "Unknown speech policy.");
            } else if ("recognition-status".equals(request.optString("operation"))) {
                session.recognize(language, true);
            } else if ("synthesis-status".equals(request.optString("operation"))) {
                session.speak(null, language);
            } else if ("speak".equals(request.optString("operation"))) {
                session.speak(request.optString("text"), language);
            } else if ("recognize".equals(request.optString("operation"))) {
                session.recognize(language, false);
            } else {
                session.finish("unsupported", "This speech operation is unavailable.");
            }
        } catch (SecurityException e) {
            session.finish("denied", "Speech access was denied.");
        } catch (RuntimeException e) {
            session.finish("failed", "The speech provider could not start.");
        }
    }

    void cancel() {
        if (active != null) active.finish("cancelled", "Speech cancelled.");
    }

    private final class Session {
        private final Consumer<JSONObject> done;
        private final String policy;
        private final Runnable timeout = () -> finish("failed", "The speech operation timed out.");
        private AlertDialog dialog;
        private TextToSpeech tts;
        private SpeechRecognizer recognizer;
        private boolean checkingSupport;

        Session(Consumer<JSONObject> done, String policy) { this.done = done; this.policy = policy; }

        boolean localRequested() { return REQUIRE.equals(policy) || PREFER.equals(policy); }

        private void status(boolean recognition, boolean available, String language, String local,
                            Set<String> supported, Set<String> installed) {
            String microphone = !recognition ? "notRequired" :
                host.checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED ? "granted" : "notGranted";
            finish(JSON.object("status", "completed", "speechCapabilities", JSON.object(
                "provider", !recognition ? "TextToSpeech" : hasLocalRecognizer(host) ? "SpeechRecognizer.onDevice" : "SpeechRecognizer",
                "configured", !recognition || host.canUseMicrophone(), "microphone", microphone,
                "recognition", "notRequired", "providerAvailable", available,
                "language", language, "onDevice", local, "supportedLanguages", new JSONArray(supported),
                "installedOnDeviceLanguages", new JSONArray(installed))));
        }

        void speak(String text, String language) {
            if (!canSpeak(host)) {
                if (text == null) {
                    status(false, false, "unavailable", "unavailable", Collections.emptySet(), Collections.emptySet());
                    return;
                }
                finish("unsupported", "No text-to-speech engine is installed.");
                return;
            }
            if (text != null && (text.length() > TextToSpeech.getMaxSpeechInputLength() || !validText(text))) {
                finish("failed", "The text is empty or exceeds the speech limit.");
                return;
            }
            if (text == null) host.main.postDelayed(timeout, 10_000L);
            else show("Text to speech", "Preparing speech…", 300_000L);
            tts = new TextToSpeech(host, status -> host.main.post(() -> startSpeaking(status, text, language)));
        }

        private void startSpeaking(int status, String text, String language) {
            if (active != this) return;
            try {
                if (status != TextToSpeech.SUCCESS) {
                    if (text == null) status(false, false, "unknown", "unknown", Collections.emptySet(), Collections.emptySet());
                    else finish(REQUIRE.equals(policy) ? "unsupported" : "failed", "The text-to-speech engine could not initialize.");
                    return;
                }
                if (text == null) { voiceStatus(language); return; }
                boolean local = localRequested() && selectLocalVoice(language);
                if (!local && REQUIRE.equals(policy)) {
                    finish("unsupported", "No installed local voice is available for this language.");
                    return;
                }
                if (!local && !language.isEmpty() && tts.setLanguage(Locale.forLanguageTag(language)) < 0) {
                    finish("unsupported", "The text-to-speech engine does not support this language.");
                    return;
                }
                tts.setAudioAttributes(new AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build());
                int listenerStatus = tts.setOnUtteranceProgressListener(new UtteranceProgressListener() {
                    @Override public void onStart(String id) {}
                    @Override public void onDone(String id) { settled(id, "completed", "Speech finished."); }
                    @Override public void onError(String id) { settled(id, "failed", "The text-to-speech engine could not speak."); }
                    @Override public void onError(String id, int error) {
                        if (local && error == TextToSpeech.ERROR_NOT_INSTALLED_YET) {
                            settled(id, "unsupported", "The local voice is not installed.");
                        } else onError(id);
                    }
                    @Override public void onStop(String id, boolean interrupted) { settled(id, "cancelled", "Speech cancelled."); }
                });
                if (listenerStatus != TextToSpeech.SUCCESS ||
                        tts.speak(text, TextToSpeech.QUEUE_FLUSH, null, UTTERANCE_ID) != TextToSpeech.SUCCESS) {
                    finish("failed", "The text-to-speech engine could not speak.");
                    return;
                }
                dialog.setMessage("Speaking…");
            } catch (RuntimeException e) {
                finish("failed", "The text-to-speech engine could not speak.");
            }
        }

        private Locale voiceLocale(String language) {
            if (!language.isEmpty()) return Locale.forLanguageTag(language);
            Voice voice = tts.getVoice();
            return voice == null ? Locale.getDefault() : voice.getLocale();
        }

        private boolean selectLocalVoice(String language) {
            Locale target = voiceLocale(language);
            Set<Voice> voices = tts.getVoices();
            if (voices == null) return false;
            for (Voice voice : voices) {
                if (matches(target, voice.getLocale()) && installedLocal(voice) && tts.setVoice(voice) == TextToSpeech.SUCCESS) {
                    Voice selected = tts.getVoice();
                    if (selected != null && selected.getName().equals(voice.getName()) && installedLocal(selected)
                            && matches(target, selected.getLocale())) return true;
                }
            }
            return false;
        }

        private void voiceStatus(String language) {
            Locale target = voiceLocale(language);
            Set<Voice> voices = tts.getVoices();
            Set<String> supported = new TreeSet<>(), installed = new TreeSet<>();
            boolean found = false, local = false;
            if (voices != null) for (Voice voice : voices) {
                boolean match = matches(target, voice.getLocale());
                found |= match;
                addLanguage(supported, voice.getLocale().toLanguageTag());
                if (installedLocal(voice)) {
                    local |= match;
                    addLanguage(installed, voice.getLocale().toLanguageTag());
                }
            }
            status(false, true, availability(found, voices != null), availability(local, voices != null), supported, installed);
        }

        private void settled(String id, String status, String message) {
            if (UTTERANCE_ID.equals(id)) host.main.post(() -> finish(status, message));
        }

        void recognize(String language, boolean query) {
            boolean local = (query || localRequested()) && hasLocalRecognizer(host);
            if (!local && REQUIRE.equals(policy)) {
                finish("unsupported", "No on-device recognizer is available.");
                return;
            }
            if (!local && !SpeechRecognizer.isRecognitionAvailable(host)) {
                if (query) {
                    status(true, false, "unavailable", "unavailable", Collections.emptySet(), Collections.emptySet());
                    return;
                }
                finish("unsupported", "No speech recognizer is installed.");
                return;
            }
            Intent intent = new Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
                .putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
                .putExtra(RecognizerIntent.EXTRA_MAX_RESULTS, 1);
            if (!language.isEmpty()) intent.putExtra(RecognizerIntent.EXTRA_LANGUAGE, language);
            if (query && Build.VERSION.SDK_INT < 33) {
                unknownSupport(local);
                return;
            }
            if (local) {
                try {
                    recognizer = SpeechRecognizer.createOnDeviceSpeechRecognizer(host);
                } catch (UnsupportedOperationException unavailable) {
                    if (query) { unknownSupport(false); return; }
                    fallback(intent);
                    return;
                }
            } else recognizer = SpeechRecognizer.createSpeechRecognizer(host);
            if ((query || local) && Build.VERSION.SDK_INT >= 33) {
                checkingSupport = true;
                host.main.postDelayed(timeout, 10_000L);
                Api33.check(recognizer, intent, host, support -> {
                    if (active != this || !checkingSupport) return;
                    checkingSupport = false;
                    host.main.removeCallbacks(timeout);
                    try {
                        if (query) {
                            if (support == null) unknownSupport(local);
                            else support.report(this, language, local);
                        } else if (support != null && !support.installedFor(language)) {
                            fallback(intent);
                        } else listen(intent, true);
                    } catch (RuntimeException failure) {
                        finish("failed", "The speech provider could not start.");
                    }
                });
            } else listen(intent, local);
        }

        private void unknownSupport(boolean local) {
            status(true, local || SpeechRecognizer.isRecognitionAvailable(host), "unknown", local ? "unknown" : "unavailable",
                Collections.emptySet(), Collections.emptySet());
        }

        private void fallback(Intent intent) {
            if (!PREFER.equals(policy) || !SpeechRecognizer.isRecognitionAvailable(host)) {
                finish("unsupported", "No installed on-device recognizer supports this language.");
                return;
            }
            if (recognizer != null) recognizer.destroy();
            recognizer = SpeechRecognizer.createSpeechRecognizer(host);
            listen(intent, false);
        }

        private void listen(Intent intent, boolean local) {
            if (local) intent.putExtra(RecognizerIntent.EXTRA_PREFER_OFFLINE, true);
            recognizer.setRecognitionListener(new RecognitionListener() {
                @Override public void onResults(Bundle results) {
                    if (active != Session.this) return;
                    String transcript = bestTranscript(results);
                    if (validText(transcript)) {
                        finish(JSON.object("status", "completed", "transcript", transcript));
                    } else {
                        finish("failed", "No usable transcript was returned.");
                    }
                }
                @Override public void onError(int error) {
                    switch (error) {
                    case SpeechRecognizer.ERROR_INSUFFICIENT_PERMISSIONS:
                        finish("denied", "Microphone access was denied.");
                        break;
                    case SpeechRecognizer.ERROR_LANGUAGE_NOT_SUPPORTED:
                        finish("unsupported", "The recognizer does not support this language.");
                        break;
                    case SpeechRecognizer.ERROR_LANGUAGE_UNAVAILABLE:
                        finish("unsupported", "Speech recognition data for this language is unavailable.");
                        break;
                    case SpeechRecognizer.ERROR_NO_MATCH:
                    case SpeechRecognizer.ERROR_SPEECH_TIMEOUT:
                        finish("failed", "No speech was recognized.");
                        break;
                    default:
                        finish("failed", "The speech recognizer could not complete.");
                    }
                }
                @Override public void onReadyForSpeech(Bundle params) {}
                @Override public void onBeginningOfSpeech() {}
                @Override public void onRmsChanged(float rmsdB) {}
                @Override public void onBufferReceived(byte[] buffer) {}
                @Override public void onEndOfSpeech() {}
                @Override public void onPartialResults(Bundle results) {}
                @Override public void onEvent(int event, Bundle params) {}
            });
            show("Speech recognition", local ? "Listening on device…" : "Listening… Your Android speech provider may process audio online.", 30_000L);
            recognizer.startListening(intent);
        }

        private void show(String title, String message, long limit) {
            dialog = new AlertDialog.Builder(host).setTitle(title).setMessage(message)
                .setNegativeButton("Cancel", (dialog, button) -> finish("cancelled", "Speech cancelled."))
                .setOnCancelListener(dialog -> finish("cancelled", "Speech cancelled.")).show();
            host.main.postDelayed(timeout, limit);
        }

        private void finish(String status, String message) {
            finish(Services.outcome(status, message));
        }

        private void finish(JSONObject outcome) {
            if (active != this) return;
            active = null;
            host.main.removeCallbacks(timeout);
            if (dialog != null) dialog.dismiss();
            if (recognizer != null) {
                recognizer.cancel();
                recognizer.destroy();
            }
            if (tts != null) {
                tts.stop();
                tts.shutdown();
            }
            done.accept(outcome);
        }
    }

    private static boolean installedLocal(Voice voice) {
        return !voice.isNetworkConnectionRequired() && voice.getFeatures() != null &&
            !voice.getFeatures().contains(TextToSpeech.Engine.KEY_FEATURE_NOT_INSTALLED);
    }

    private static boolean matches(Locale target, Locale offered) {
        return !target.getLanguage().isEmpty() && target.getLanguage().equals(offered.getLanguage())
            && (target.getCountry().isEmpty() || target.getCountry().equals(offered.getCountry()))
            && (target.getScript().isEmpty() || target.getScript().equals(offered.getScript()));
    }

    private static String availability(boolean available, boolean known) {
        return !known ? "unknown" : available ? "available" : "unavailable";
    }

    private static void addLanguage(Set<String> tags, String tag) {
        Locale locale = Locale.forLanguageTag(tag);
        String normalized = locale.toLanguageTag();
        if (tags.size() < 512 && !locale.getLanguage().isEmpty() && normalized.length() <= 64) tags.add(normalized);
    }

    private static final class Languages {
        final Set<String> supported = new TreeSet<>(), installed = new TreeSet<>();
        boolean missingModel;

        void add(Collection<String> tags) {
            for (String tag : tags) addLanguage(supported, tag);
        }

        boolean contains(Set<String> tags, String language) {
            Locale target = language.isEmpty() ? Locale.getDefault() : Locale.forLanguageTag(language);
            for (String tag : tags) if (matches(target, Locale.forLanguageTag(tag))) return true;
            return false;
        }

        boolean installedFor(String language) { return contains(installed, language); }

        void report(Session session, String language, boolean local) {
            session.status(true, true, availability(missingModel || contains(supported, language), true),
                availability(local && installedFor(language), true), supported, local ? installed : Collections.emptySet());
        }
    }

    private static final class Api33 {
        static void check(SpeechRecognizer recognizer, Intent intent, GofastrActivity host, Consumer<Languages> done) {
            recognizer.checkRecognitionSupport(intent, host.main::post, new RecognitionSupportCallback() {
                @Override public void onSupportResult(RecognitionSupport result) {
                    Languages languages = new Languages();
                    for (String tag : result.getInstalledOnDeviceLanguages()) addLanguage(languages.installed, tag);
                    languages.add(languages.installed);
                    languages.add(result.getSupportedOnDeviceLanguages());
                    languages.add(result.getPendingOnDeviceLanguages());
                    languages.add(result.getOnlineLanguages());
                    done.accept(languages);
                }
                @Override public void onError(int error) {
                    if (error == SpeechRecognizer.ERROR_LANGUAGE_NOT_SUPPORTED || error == SpeechRecognizer.ERROR_LANGUAGE_UNAVAILABLE) {
                        // A missing model confirms support for the requested language
                        // without supplying an inventory of installed languages.
                        Languages languages = new Languages();
                        languages.missingModel = error == SpeechRecognizer.ERROR_LANGUAGE_UNAVAILABLE;
                        done.accept(languages);
                    } else done.accept(null);
                }
            });
        }
    }

    private static String bestTranscript(Bundle results) {
        if (results == null) return null;
        try {
            ArrayList<String> matches = results.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION);
            return matches == null || matches.isEmpty() ? null : matches.get(0);
        } catch (RuntimeException invalidResult) {
            return null;
        }
    }

    private static boolean validText(String text) {
        if (text == null || text.length() > MAX_TEXT_BYTES ||
                text.getBytes(StandardCharsets.UTF_8).length > MAX_TEXT_BYTES) return false;
        boolean nonblank = false;
        for (int i = 0; i < text.length();) {
            int c = text.codePointAt(i);
            if (Character.getType(c) == Character.SURROGATE ||
                    (Character.isISOControl(c) && c != '\n' && c != '\t')) return false;
            if (!Character.isWhitespace(c) && !Character.isSpaceChar(c)) nonblank = true;
            i += Character.charCount(c);
        }
        return nonblank;
    }
}
