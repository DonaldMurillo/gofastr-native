package dev.gofastr.nativeui;

import android.app.Activity;
import android.os.Bundle;

/** Receives the browser redirect without opening an app screen or a Go connection. */
public final class OAuthCallbackActivity extends Activity {
    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        try {
            if (state == null) OAuthLogin.receive(getIntent());
        } finally {
            finish();
        }
    }
}
