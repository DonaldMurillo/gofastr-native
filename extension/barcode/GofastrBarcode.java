package dev.gofastr.nativeui;

import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.provider.MediaStore;
import barcodebind.Barcodebind;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONObject;

/**
 * Serves scanner/v1 using the same offline decoder for camera frames, photos and images.
 * A scan starts only from an admitted action (adapter API 2's explicit-action flag);
 * the overloads without the flag count as not admitted.
 */
public final class GofastrBarcode implements Extensions.ServiceFactory {
    private static final String LIVE = "live", PHOTO = "photo", IMAGE = "image";
    private static final int MAX_IMAGE_BYTES = 16 << 20;
    private static final long MAX_SOURCE_PIXELS = 100_000_000L;

    @Override public Map<String,String> capabilities(ExtensionHost host) {
        return Collections.singletonMap("scanner/v1", "available");
    }

    @Override public Map<String,List<String>> supportedOperations(ExtensionHost host) {
        return Collections.singletonMap("scanner/v1", modes(host));
    }

    private static List<String> modes(ExtensionHost host) {
        List<String> modes = new ArrayList<>();
        PackageManager packages = host.activity().getPackageManager();
        if (host.canUseCamera() && packages.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY)) {
            if (GofastrLiveBarcode.cameraId() >= 0) modes.add(LIVE);
            if (new Intent(MediaStore.ACTION_IMAGE_CAPTURE).resolveActivity(packages) != null) modes.add(PHOTO);
        }
        modes.add(IMAGE);
        return modes;
    }

    /** Direct calls without the admission flag count as not admitted. */
    @Override public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception {
        perform(host, request, false, null, result);
    }

    @Override public void perform(ExtensionHost host, JSONObject request, boolean admittedAction,
                                  Consumer<JSONObject> result) throws Exception {
        perform(host, request, admittedAction, null, result);
    }

    /**
     * Runs a scanner/v1 request. Every mode opens UI: the mode chooser, the
     * camera with its permission prompt, or the image picker. Unless
     * admittedAction says the request comes from a current foreground user
     * action, the request settles as cancelled before any of them opens.
     */
    @Override public void perform(ExtensionHost host, JSONObject request, boolean admittedAction, Object owner,
                                  Consumer<JSONObject> result) throws Exception {
        String scan = request.toString();
        if (!Barcodebind.supports(scan)) {
            result.accept(Services.outcome("unsupported", "Android cannot read the requested code formats."));
            return;
        }
        if (!admittedAction) {
            result.accept(Services.outcome("cancelled", "Barcode scanning requires a user action."));
            return;
        }
        List<String> modes = modes(host);
        String requested = request.optString("mode");
        if (!requested.isEmpty()) {
            if (modes.contains(requested)) start(host, request.optString("title"), scan, requested, result);
            else result.accept(Services.outcome("unsupported", "The requested scan mode is unavailable."));
            return;
        }
        String[] choices = new String[modes.size()];
        for (int i = 0; i < choices.length; i++) {
            switch (modes.get(i)) {
                case LIVE: choices[i] = "Scan live"; break;
                case PHOTO: choices[i] = "Take photo"; break;
                default: choices[i] = "Choose image";
            }
        }
        boolean[] chosen = {false};
        AlertDialog dialog = new AlertDialog.Builder(host.activity()).setTitle(request.optString("title"))
            .setItems(choices, (d, which) -> {
                chosen[0] = true;
                start(host, request.optString("title"), scan, modes.get(which), result);
            })
            .setNegativeButton("Cancel", null)
            .create();
        dialog.setOnDismissListener(d -> { if (!chosen[0]) result.accept(Services.outcome("cancelled", "Scan cancelled.")); });
        dialog.show();
    }

    private static void start(ExtensionHost host, String title, String scan, String mode, Consumer<JSONObject> result) {
        if (LIVE.equals(mode)) new GofastrLiveBarcode(host, title, scan, result).start();
        else startStill(host, scan, PHOTO.equals(mode), result);
    }

    private static void startStill(ExtensionHost host, String scan, boolean camera, Consumer<JSONObject> result) {
        Consumer<Uri> selected = uri -> host.execute(() -> {
            JSONObject outcome;
            try {
                InputStream input = camera ? new FileInputStream(uri.getPath()) : host.activity().getContentResolver().openInputStream(uri);
                String decoded = decode(scan, host.readBounded(input, MAX_IMAGE_BYTES));
                outcome = decoded.isEmpty()
                    ? Services.outcome("failed", "No supported code was found in the image.")
                    : JSON.object("status", "completed", "scan", new JSONObject(decoded));
            } catch (SecurityException e) {
                outcome = Services.outcome("denied", "Access to the image was denied.");
            } catch (Exception e) {
                outcome = Services.outcome("failed", "The image could not be scanned.");
            }
            JSONObject settled = outcome;
            host.post(() -> {
                if (camera) host.releaseCapture();
                result.accept(settled);
            });
        });
        if (camera) host.capturePhoto(selected);
        else host.choose(new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("image/*"), selected);
    }

    private static String decode(String scan, byte[] data) throws Exception {
        BitmapFactory.Options options = new BitmapFactory.Options();
        options.inJustDecodeBounds = true;
        BitmapFactory.decodeByteArray(data, 0, data.length, options);
        int width = options.outWidth, height = options.outHeight;
        if (width < 1 || height < 1 || (long) width * height > MAX_SOURCE_PIXELS) throw new IOException("Invalid image dimensions");
        long limit = Barcodebind.maxDimension();
        int sample = 1;
        while ((Math.max(width, height) + (long) sample - 1) / sample > limit) sample *= 2;
        options.inJustDecodeBounds = false;
        options.inSampleSize = sample;
        options.inPreferredConfig = Bitmap.Config.ARGB_8888;
        Bitmap bitmap = BitmapFactory.decodeByteArray(data, 0, data.length, options);
        if (bitmap == null) throw new IOException("Invalid image");
        try {
            width = bitmap.getWidth();
            height = bitmap.getHeight();
            if (width > limit || height > limit) throw new IOException("Image exceeds decode dimensions");
            byte[] pixels = new byte[width * height];
            int[] row = new int[width];
            for (int y = 0; y < height; y++) {
                bitmap.getPixels(row, 0, width, 0, y, width, 1);
                for (int x = 0; x < width; x++) {
                    int color = row[x], opacity = color >>> 24;
                    int gray = (306 * ((color >>> 16) & 255) + 601 * ((color >>> 8) & 255) + 117 * (color & 255)) >>> 10;
                    pixels[y * width + x] = (byte) ((gray * opacity + 255 * (255 - opacity)) / 255);
                }
            }
            return Barcodebind.decode(scan, pixels, width, height);
        } finally {
            bitmap.recycle();
        }
    }
}
