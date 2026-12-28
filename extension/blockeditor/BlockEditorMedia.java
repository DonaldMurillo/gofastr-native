package dev.gofastr.blockeditor;

import android.app.Activity;
import android.app.Dialog;
import android.content.ClipData;
import android.content.ContentResolver;
import android.content.Intent;
import android.content.res.AssetFileDescriptor;
import android.database.Cursor;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.ImageDecoder;
import android.graphics.Matrix;
import android.graphics.Paint;
import android.media.ExifInterface;
import android.net.Uri;
import android.os.Build;
import android.provider.OpenableColumns;
import android.util.TypedValue;
import android.view.GestureDetector;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.ScaleGestureDetector;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.ThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import java.util.function.Consumer;

/**
 * The Android parts of picture blocks: decoding within bounds, preparing a
 * picked photo for upload, the system picker and the large view with zoom.
 */
final class BlockEditorMedia {
    private BlockEditorMedia() {}

    // A loader or uploader may wait for as long as the app lets it. Such work
    // has threads of its own, so it cannot hold up the renderer's saves, and a
    // cancellation never waits behind the work it is meant to end.
    private static final ExecutorService WORK = pool(BlockEditorCore.MAX_PICTURE_LOADS + 2, "gofastr-blockeditor-pictures");
    private static final ExecutorService CANCELS = pool(1, "gofastr-blockeditor-cancel");

    private static ExecutorService pool(int threads, String name) {
        ThreadPoolExecutor pool = new ThreadPoolExecutor(threads, threads, 30, TimeUnit.SECONDS, new LinkedBlockingQueue<>(), work -> {
            Thread thread = new Thread(work, name);
            thread.setDaemon(true);
            return thread;
        });
        pool.allowCoreThreadTimeOut(true);
        return pool;
    }

    /** Runs a picture load or upload off the main thread. */
    static void work(Runnable work) {
        WORK.execute(work);
    }

    /** Runs a cancellation, which returns at once, apart from the work it ends. */
    static void cancel(Runnable work) {
        CANCELS.execute(work);
    }

    /** A picked photo as it is sent: a JPEG the right way up, without the data a camera adds. */
    static final class Prepared {
        final byte[] jpeg;
        final Bitmap preview;
        final String name;

        Prepared(byte[] jpeg, Bitmap preview, String name) {
            this.jpeg = jpeg;
            this.preview = preview;
            this.name = name;
        }
    }

    /** Decodes loaded bytes no larger than limit pixels on either edge. Returns null for bytes that are no picture. */
    static Bitmap decodeForScreen(byte[] data, int limit) {
        if (data == null || data.length == 0) return null;
        BitmapFactory.Options bounds = new BitmapFactory.Options();
        bounds.inJustDecodeBounds = true;
        BitmapFactory.decodeByteArray(data, 0, data.length, bounds);
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null;
        BitmapFactory.Options options = new BitmapFactory.Options();
        options.inSampleSize = BlockEditorCore.sampleSize(bounds.outWidth, bounds.outHeight, limit);
        try {
            Bitmap bitmap = BitmapFactory.decodeByteArray(data, 0, data.length, options);
            if (bitmap == null) return null;
            // A camera may store a photo on its side and say so in its Exif data.
            int orientation = ExifInterface.ORIENTATION_NORMAL;
            try (InputStream in = new ByteArrayInputStream(data)) {
                orientation = new ExifInterface(in).getAttributeInt(ExifInterface.TAG_ORIENTATION, ExifInterface.ORIENTATION_NORMAL);
            } catch (IOException | RuntimeException unknown) {
                orientation = ExifInterface.ORIENTATION_NORMAL;
            }
            return upright(bitmap, orientation);
        } catch (OutOfMemoryError tooLarge) {
            return null;
        }
    }

    /** Turns a bitmap the way its Exif orientation says. */
    private static Bitmap upright(Bitmap bitmap, int orientation) {
        Matrix turn = new Matrix();
        switch (orientation) {
            case ExifInterface.ORIENTATION_FLIP_HORIZONTAL: turn.setScale(-1, 1); break;
            case ExifInterface.ORIENTATION_ROTATE_180: turn.setRotate(180); break;
            case ExifInterface.ORIENTATION_FLIP_VERTICAL: turn.setScale(1, -1); break;
            case ExifInterface.ORIENTATION_TRANSPOSE: turn.setRotate(90); turn.postScale(-1, 1); break;
            case ExifInterface.ORIENTATION_ROTATE_90: turn.setRotate(90); break;
            case ExifInterface.ORIENTATION_TRANSVERSE: turn.setRotate(270); turn.postScale(-1, 1); break;
            case ExifInterface.ORIENTATION_ROTATE_270: turn.setRotate(270); break;
            default: return bitmap;
        }
        Bitmap turned = Bitmap.createBitmap(bitmap, 0, 0, bitmap.getWidth(), bitmap.getHeight(), turn, true);
        if (turned != bitmap) bitmap.recycle();
        return turned;
    }

    /**
     * Reads a picked picture, turns it the right way up, shrinks it to
     * MAX_PICTURE_UPLOAD_DIMENSION and writes it as a JPEG of at most
     * MAX_PICTURE_UPLOAD_BYTES. Run it off the main thread.
     */
    static Prepared prepare(ContentResolver resolver, Uri uri) throws IOException {
        long length = -1;
        try (AssetFileDescriptor file = resolver.openAssetFileDescriptor(uri, "r")) {
            if (file != null) length = file.getLength();
        } catch (IOException | RuntimeException unknown) {
            length = -1;
        }
        if (length > BlockEditorCore.MAX_PICTURE_SOURCE_BYTES) throw new IOException("picture is too large");
        Bitmap decoded;
        try {
            decoded = Build.VERSION.SDK_INT >= 28 ? Modern.decode(resolver, uri) : decodeLegacy(resolver, uri);
        } catch (OutOfMemoryError tooLarge) {
            throw new IOException("picture is too large");
        }
        if (decoded == null || decoded.getWidth() <= 0 || decoded.getHeight() <= 0) throw new IOException("not a picture");
        int[] size = BlockEditorCore.fitWithin(decoded.getWidth(), decoded.getHeight(), BlockEditorCore.MAX_PICTURE_UPLOAD_DIMENSION);
        // JPEG has no see-through parts, so the picture is drawn on white.
        Bitmap flat = Bitmap.createBitmap(size[0], size[1], Bitmap.Config.ARGB_8888);
        Canvas canvas = new Canvas(flat);
        canvas.drawColor(Color.WHITE);
        Matrix fit = new Matrix();
        fit.setScale(size[0] / (float) decoded.getWidth(), size[1] / (float) decoded.getHeight());
        canvas.drawBitmap(decoded, fit, new Paint(Paint.FILTER_BITMAP_FLAG | Paint.ANTI_ALIAS_FLAG));
        if (decoded != flat) decoded.recycle();
        for (int quality : new int[] {86, 70, 50}) {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            if (flat.compress(Bitmap.CompressFormat.JPEG, quality, out) && out.size() <= BlockEditorCore.MAX_PICTURE_UPLOAD_BYTES) {
                return new Prepared(out.toByteArray(), flat, BlockEditorCore.pictureName(displayName(resolver, uri)));
            }
        }
        throw new IOException("picture is too large");
    }

    private static String displayName(ContentResolver resolver, Uri uri) {
        try (Cursor cursor = resolver.query(uri, new String[] {OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (cursor != null && cursor.moveToFirst() && !cursor.isNull(0)) return cursor.getString(0);
        } catch (RuntimeException unknown) {
            // The name is only a hint for the app.
        }
        return "";
    }

    /** ImageDecoder applies the orientation a camera stored and reads HEIC. */
    private static final class Modern {
        static Bitmap decode(ContentResolver resolver, Uri uri) throws IOException {
            return ImageDecoder.decodeBitmap(ImageDecoder.createSource(resolver, uri), (decoder, info, source) -> {
                decoder.setAllocator(ImageDecoder.ALLOCATOR_SOFTWARE);
                decoder.setTargetSampleSize(BlockEditorCore.sampleSize(
                    info.getSize().getWidth(), info.getSize().getHeight(), 2 * BlockEditorCore.MAX_PICTURE_UPLOAD_DIMENSION));
            });
        }
    }

    private static Bitmap decodeLegacy(ContentResolver resolver, Uri uri) throws IOException {
        BitmapFactory.Options bounds = new BitmapFactory.Options();
        bounds.inJustDecodeBounds = true;
        try (InputStream in = resolver.openInputStream(uri)) {
            if (in == null) throw new IOException("picture cannot be read");
            BitmapFactory.decodeStream(in, null, bounds);
        }
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null;
        BitmapFactory.Options options = new BitmapFactory.Options();
        options.inSampleSize = BlockEditorCore.sampleSize(bounds.outWidth, bounds.outHeight, 2 * BlockEditorCore.MAX_PICTURE_UPLOAD_DIMENSION);
        Bitmap bitmap;
        try (InputStream in = resolver.openInputStream(uri)) {
            if (in == null) throw new IOException("picture cannot be read");
            bitmap = BitmapFactory.decodeStream(in, null, options);
        }
        if (bitmap == null) return null;
        int orientation = ExifInterface.ORIENTATION_NORMAL;
        try (InputStream in = resolver.openInputStream(uri)) {
            if (in != null) orientation = new ExifInterface(in).getAttributeInt(ExifInterface.TAG_ORIENTATION, ExifInterface.ORIENTATION_NORMAL);
        } catch (IOException | RuntimeException unknown) {
            orientation = ExifInterface.ORIENTATION_NORMAL;
        }
        return upright(bitmap, orientation);
    }

    /** A box with the shape of its picture, so the text below does not jump when the picture arrives. */
    static final class PictureFrame extends FrameLayout {
        private int pictureWidth;
        private int pictureHeight;
        private boolean wraps;
        private final int maxHeight;

        PictureFrame(Activity activity, int maxHeight) {
            super(activity);
            this.maxHeight = maxHeight;
        }

        /** Sets the size of the picture in pixels, or 0 when it is not known yet. */
        void setPictureSize(int width, int height) {
            if (width == pictureWidth && height == pictureHeight && !wraps) return;
            pictureWidth = width;
            pictureHeight = height;
            wraps = false;
            requestLayout();
        }

        /** Shows text only, as high as the text. */
        void wrapContent() {
            if (wraps) return;
            wraps = true;
            requestLayout();
        }

        @Override
        protected void onMeasure(int widthSpec, int heightSpec) {
            int available = MeasureSpec.getSize(widthSpec);
            if (wraps || available <= 0) {
                super.onMeasure(widthSpec, heightSpec);
                return;
            }
            float density = getResources().getDisplayMetrics().density;
            int width = available;
            int height = available * 9 / 16;
            if (pictureWidth > 0 && pictureHeight > 0) {
                // A small picture is not blown up to the width of the page.
                width = Math.min(available, Math.max(Math.round(48 * density), Math.round(pictureWidth * density)));
                height = Math.round(width * (pictureHeight / (float) pictureWidth));
            }
            if (height > maxHeight) {
                if (pictureWidth > 0 && pictureHeight > 0) width = Math.max(1, Math.round(maxHeight * (pictureWidth / (float) pictureHeight)));
                height = maxHeight;
            }
            super.onMeasure(MeasureSpec.makeMeasureSpec(width, MeasureSpec.EXACTLY), MeasureSpec.makeMeasureSpec(Math.max(1, height), MeasureSpec.EXACTLY));
        }
    }

    /** Shows one picture that two fingers zoom, one finger moves and a double tap enlarges. */
    static final class ZoomView extends View {
        private static final float MAX_ZOOM = 5f;
        private final Bitmap bitmap;
        private final Matrix matrix = new Matrix();
        private final Paint paint = new Paint(Paint.FILTER_BITMAP_FLAG | Paint.ANTI_ALIAS_FLAG);
        private final ScaleGestureDetector pinch;
        private final GestureDetector taps;
        private float zoom = 1f;
        private float offsetX;
        private float offsetY;
        private Runnable onZoom = () -> {};

        ZoomView(Activity activity, Bitmap bitmap) {
            super(activity);
            this.bitmap = bitmap;
            pinch = new ScaleGestureDetector(activity, new ScaleGestureDetector.SimpleOnScaleGestureListener() {
                @Override
                public boolean onScale(ScaleGestureDetector detector) {
                    setZoom(zoom * detector.getScaleFactor());
                    return true;
                }
            });
            taps = new GestureDetector(activity, new GestureDetector.SimpleOnGestureListener() {
                @Override
                public boolean onDoubleTap(MotionEvent event) {
                    setZoom(zoom > 1f ? 1f : 2.5f);
                    return true;
                }

                @Override
                public boolean onScroll(MotionEvent first, MotionEvent event, float dx, float dy) {
                    offsetX -= dx;
                    offsetY -= dy;
                    invalidate();
                    return true;
                }
            });
        }

        void onZoomChanged(Runnable listener) {
            onZoom = listener == null ? () -> {} : listener;
        }

        float zoom() {
            return zoom;
        }

        boolean canZoomIn() {
            return zoom < MAX_ZOOM;
        }

        void setZoom(float next) {
            zoom = Math.max(1f, Math.min(MAX_ZOOM, next));
            if (zoom == 1f) {
                offsetX = 0;
                offsetY = 0;
            }
            invalidate();
            onZoom.run();
        }

        @Override
        public boolean onTouchEvent(MotionEvent event) {
            pinch.onTouchEvent(event);
            taps.onTouchEvent(event);
            if (event.getActionMasked() == MotionEvent.ACTION_UP) performClick();
            return true;
        }

        @Override
        public boolean performClick() {
            return super.performClick();
        }

        @Override
        protected void onDraw(Canvas canvas) {
            super.onDraw(canvas);
            if (bitmap.isRecycled() || getWidth() <= 0 || getHeight() <= 0) return;
            float fit = Math.min(getWidth() / (float) bitmap.getWidth(), getHeight() / (float) bitmap.getHeight());
            float scale = fit * zoom;
            float width = bitmap.getWidth() * scale;
            float height = bitmap.getHeight() * scale;
            // The picture stays on screen: it moves only as far as it is larger than the view.
            float roomX = Math.max(0, (width - getWidth()) / 2);
            float roomY = Math.max(0, (height - getHeight()) / 2);
            offsetX = Math.max(-roomX, Math.min(roomX, offsetX));
            offsetY = Math.max(-roomY, Math.min(roomY, offsetY));
            matrix.setScale(scale, scale);
            matrix.postTranslate((getWidth() - width) / 2 + offsetX, (getHeight() - height) / 2 + offsetY);
            canvas.drawBitmap(bitmap, matrix, paint);
        }
    }

    /** Opens a picture large, with pinch zoom and buttons that do the same without a gesture. */
    static Dialog showLarge(Activity activity, Bitmap bitmap, String alt, int dp8) {
        Dialog dialog = new Dialog(activity, android.R.style.Theme_Black_NoTitleBar);
        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE);
        FrameLayout content = new FrameLayout(activity);
        content.setBackgroundColor(Color.BLACK);
        ZoomView picture = new ZoomView(activity, bitmap);
        String described = alt == null || alt.isEmpty() ? "no description" : alt;
        picture.setContentDescription("Picture: " + described);
        picture.setFocusable(true);
        content.addView(picture, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));

        LinearLayout bar = new LinearLayout(activity);
        bar.setOrientation(LinearLayout.HORIZONTAL);
        bar.setGravity(Gravity.END);
        bar.setPadding(dp8, dp8, dp8, dp8);
        Button out = barButton(activity, "\u2212", "Zoom out", dp8);
        Button in = barButton(activity, "+", "Zoom in", dp8);
        Button close = barButton(activity, "\u00d7", "Close picture", dp8);
        out.setOnClickListener(v -> picture.setZoom(picture.zoom() / 1.5f));
        in.setOnClickListener(v -> picture.setZoom(picture.zoom() * 1.5f));
        close.setOnClickListener(v -> dialog.dismiss());
        Runnable enable = () -> {
            out.setEnabled(picture.zoom() > 1f);
            in.setEnabled(picture.canZoomIn());
        };
        picture.onZoomChanged(enable);
        enable.run();
        bar.addView(out);
        bar.addView(in);
        bar.addView(close);
        content.addView(bar, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.TOP));
        dialog.setContentView(content);
        dialog.show();
        return dialog;
    }

    private static Button barButton(Activity activity, String text, String description, int dp8) {
        Button button = new Button(activity);
        button.setText(text);
        button.setContentDescription(description);
        button.setAllCaps(false);
        button.setTextColor(Color.WHITE);
        button.setTextSize(TypedValue.COMPLEX_UNIT_SP, 20);
        button.setBackgroundColor(0x33FFFFFF);
        button.setMinWidth(6 * dp8);
        button.setMinimumWidth(6 * dp8);
        button.setMinHeight(6 * dp8);
        button.setMinimumHeight(6 * dp8);
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        params.setMarginStart(dp8);
        button.setLayoutParams(params);
        return button;
    }

    /** Takes pictures pasted into a text field, on Android 12 and later. */
    static final class Paste {
        private Paste() {}

        /** onPicture gets the picture and the object that keeps it readable. It returns whether it took it. */
        static void install(EditText input, java.util.function.BiPredicate<Uri, Object> onPicture) {
            input.setOnReceiveContentListener(new String[] {"image/*"}, (view, payload) -> {
                ClipData clip = payload.getClip();
                // Text that came with a picture wins, as on the other platforms: it is pasted as usual.
                for (int i = 0; i < clip.getItemCount(); i++) {
                    if (clip.getItemAt(i).getText() != null) return payload;
                }
                for (int i = 0; i < clip.getItemCount(); i++) {
                    Uri uri = clip.getItemAt(i).getUri();
                    if (uri != null && onPicture.test(uri, payload)) return null;
                }
                return payload;
            });
        }
    }

    /**
     * Asks the system for one picture. It uses the photo picker where Android
     * has one and the document chooser elsewhere. Neither needs a permission.
     * The callback runs on main with the picture, and not at all when the
     * person picks nothing.
     */
    static void pick(Activity activity, Consumer<Uri> picked) {
        Picker.start(activity, picked);
    }

    /** Carries the picker's result back, since a component has no activity result of its own. */
    @SuppressWarnings("deprecation")
    public static final class Picker extends android.app.Fragment {
        private static final String TAG = "gofastr.blockeditor.picker";
        private static final int REQUEST = 0x6266;
        // The fragment may be rebuilt while the picker is open. The callback then is gone with its editor.
        private Consumer<Uri> picked;

        static void start(Activity activity, Consumer<Uri> picked) {
            if (activity == null || activity.isFinishing() || activity.isDestroyed()) return;
            android.app.FragmentManager manager = activity.getFragmentManager();
            Picker picker = (Picker) manager.findFragmentByTag(TAG);
            if (picker == null) {
                picker = new Picker();
                manager.beginTransaction().add(picker, TAG).commitAllowingStateLoss();
                manager.executePendingTransactions();
            }
            picker.picked = picked;
            Intent photos = new Intent("android.provider.action.PICK_IMAGES").setType("image/*");
            Intent files = new Intent(Intent.ACTION_GET_CONTENT).setType("image/*").addCategory(Intent.CATEGORY_OPENABLE);
            try {
                picker.startActivityForResult(Build.VERSION.SDK_INT >= 33 ? photos : files, REQUEST);
            } catch (RuntimeException noPicker) {
                try {
                    picker.startActivityForResult(files, REQUEST);
                } catch (RuntimeException none) {
                    picker.picked = null;
                }
            }
        }

        @Override
        public void onActivityResult(int requestCode, int resultCode, Intent data) {
            super.onActivityResult(requestCode, resultCode, data);
            if (requestCode != REQUEST) return;
            Consumer<Uri> use = picked;
            picked = null;
            if (use != null && resultCode == Activity.RESULT_OK && data != null && data.getData() != null) use.accept(data.getData());
        }
    }
}
