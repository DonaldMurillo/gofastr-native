package android.app;

import java.util.function.BiConsumer;
import java.util.function.Consumer;

public class AlertDialog {
    private BiConsumer<AlertDialog, Integer> negative;
    private Consumer<AlertDialog> cancel;
    public boolean dismissed;

    public void setOnCancelListener(Consumer<AlertDialog> listener) { cancel = listener; }
    public void show() {}
    public void dismiss() { dismissed = true; }
    public void deliverNegative() { negative.accept(this, -2); }
    public void deliverCancel() { cancel.accept(this); }

    public static class Builder {
        private final Activity activity;
        private final AlertDialog dialog = new AlertDialog();

        public Builder(Activity activity) { this.activity = activity; }
        public Builder setMessage(String message) { return this; }
        public Builder setNegativeButton(String label, BiConsumer<AlertDialog, Integer> listener) {
            dialog.negative = listener;
            return this;
        }
        public AlertDialog create() {
            activity.dialog = dialog;
            return dialog;
        }
    }
}
