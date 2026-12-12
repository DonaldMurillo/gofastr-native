package dev.gofastr.nativeui;

import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.media.MediaPlayer;
import android.util.Base64;
import android.view.View;
import android.widget.*;
import org.json.*;
import java.io.*;
import java.util.*;
import java.util.function.Consumer;

/** Reusable nativeui.Media views, with keyed images and local audio resources. */
public final class MediaContent implements Extensions.Component {
    private final GofastrActivity host;
    private final LinearLayout root;
    private Consumer<String> emit;
    private final Map<String,Item> items=new LinkedHashMap<>();
    private boolean disposed;
    public MediaContent(GofastrActivity host,JSONObject payload,Consumer<String> emit) throws Exception {this.host=host;root=host.column();update(payload,emit);}
    @Override public View view(){return root;}
    @Override public void update(JSONObject payload,Consumer<String> emitter) throws Exception {
        if(disposed)return;emit=emitter;LinkedHashSet<String> retained=new LinkedHashSet<>();
        JSONArray images=JSON.array(payload,"images"),files=JSON.array(payload,"attachments");
        for(int i=0;i<images.length();i++) {
            JSONObject image=images.getJSONObject(i);String key="image."+image.optString("id"),event="image."+i;retained.add(key);Item item=items.get(key);
            if(item==null){item=new Item();item.box=box();items.put(key,item);root.addView(item.box);}
            String data=image.optString("data");
            if(!data.equals(item.data)) {
                item.box.removeAllViews();if(item.bitmap!=null)item.bitmap.recycle();byte[] bytes=Base64.decode(data,Base64.DEFAULT);if(bytes.length>128<<10)throw new IOException("Preview too large");
                item.bitmap=BitmapFactory.decodeByteArray(bytes,0,bytes.length);if(item.bitmap==null || item.bitmap.getWidth()>1024 || item.bitmap.getHeight()>1024)throw new IOException("Invalid preview");
                ImageView view=new ImageView(host);view.setImageBitmap(item.bitmap);view.setAdjustViewBounds(true);view.setMaxHeight(host.dp(320));view.setScaleType(ImageView.ScaleType.FIT_CENTER);item.image=view;item.box.addView(view,new LinearLayout.LayoutParams(-1,-2));item.data=data;
            }
            item.image.setContentDescription(image.optString("alt"));GofastrActivity.identify(item.image,"native.image."+image.optString("id"));
            item.image.setOnClickListener(v->emit.accept(event));item.image.setClickable(!image.optString("destination").isEmpty());
            order(item.box,retained.size()-1);
        }
        for(int i=0;i<files.length();i++) {
            JSONObject file=files.getJSONObject(i);String key="file."+file.optString("id"),event="file."+i;retained.add(key);Item item=items.get(key);
            if(item==null){item=new Item();item.box=box();items.put(key,item);root.addView(item.box);}
            JSONObject audio=file.optJSONObject("audio");String audioData=audio==null?"":audio.optJSONObject("file").optString("data");
            if(!file.toString().equals(item.metadata)) {
                boolean preserve=audioData.equals(item.data);if(!preserve)item.releaseAudio();
                item.box.removeAllViews();
                LinearLayout card=fileCard(file);GofastrActivity.identify(card,"native.file."+file.optString("id"));card.setOnClickListener(v->emit.accept(event));item.box.addView(card);
                if(audio!=null) {
                    Item bound=item;
                    Button play=host.button("Play","native.audio.play."+file.optString("id"),v->bound.play(audio));item.play=play;item.box.addView(play);
                    SeekBar seek=new SeekBar(host);seek.setMax(audio.optInt("durationMillis"));GofastrActivity.identify(seek,"native.audio.seek."+file.optString("id"));item.seek=seek;
                    seek.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener(){public void onProgressChanged(SeekBar bar,int progress,boolean user){if(user && bound.player!=null)bound.player.seekTo(progress);}public void onStartTrackingTouch(SeekBar bar){}public void onStopTrackingTouch(SeekBar bar){}});item.box.addView(seek);
                    if(item.player!=null && item.player.isPlaying())play.setText("Pause");
                }
                item.metadata=file.toString();item.data=audioData;
            }else {
                // Existing listeners use the current event map even when payload
                // content is unchanged and only destinations were refreshed.
                View card=item.box.getChildAt(0);card.setOnClickListener(v->emit.accept(event));
            }
            order(item.box,retained.size()-1);
        }
        JSONObject preview=payload.optJSONObject("preview");
        if(preview!=null) {
            retained.add("preview");Item item=items.get("preview");if(item==null){item=new Item();item.box=box();items.put("preview",item);root.addView(item.box);}
            if(!preview.toString().equals(item.metadata)) {
                item.releasePdf();
                item.box.removeAllViews();JSONObject file=preview.getJSONObject("file");item.box.addView(fileCard(file));
                if(!preview.optString("caption").isEmpty()){TextView caption=host.text(preview.optString("caption"),14);host.appearance.apply(caption,Appearance.Tone.SECONDARY);caption.setPadding(host.dp(16),host.dp(8),host.dp(16),host.dp(16));item.box.addView(caption);}
                if(!preview.optString("previewTitle").isEmpty()){TextView heading=host.sectionLabel(preview.optString("previewTitle"));heading.setPadding(host.dp(16),host.dp(16),host.dp(16),host.dp(8));item.box.addView(heading);}
                if(!preview.optString("text").isEmpty()){TextView text=host.text(preview.optString("text"),17);text.setPadding(host.dp(16),host.dp(8),host.dp(16),host.dp(20));text.setLineSpacing(host.dp(5),1);text.setTextIsSelectable(true);GofastrActivity.identify(text,"native.file.preview.text");item.box.addView(text);}
                if(preview.has("pdf") && !preview.isNull("pdf")){item.pdf=new PdfPreview(host,preview);item.box.addView(item.pdf.view(),new LinearLayout.LayoutParams(-1,-2));}
                item.metadata=preview.toString();
            }
            order(item.box,retained.size()-1);
        }
        Iterator<Map.Entry<String,Item>> iterator=items.entrySet().iterator();while(iterator.hasNext()){Map.Entry<String,Item> entry=iterator.next();if(!retained.contains(entry.getKey())){entry.getValue().dispose();root.removeView(entry.getValue().box);iterator.remove();}}
    }
    private LinearLayout box() {
        LinearLayout box=host.column();host.appearance.apply(box,Appearance.Tone.SURFACE);box.setClipToOutline(true);
        LinearLayout.LayoutParams layout=new LinearLayout.LayoutParams(-1,-2);layout.topMargin=host.dp(12);box.setLayoutParams(layout);return box;
    }
    private LinearLayout fileCard(JSONObject file) {
        LinearLayout card=host.row();card.setPadding(host.dp(16),host.dp(16),host.dp(16),host.dp(16));card.setMinimumHeight(host.dp(80));
        TextView icon=host.text("",18);icon.setCompoundDrawables(host.appearance.icon(file.optString("icon"),host.accent(),28),null,null,null);icon.setPadding(0,0,host.dp(16),0);icon.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);card.addView(icon);
        LinearLayout labels=host.column();TextView name=host.text(file.optString("name"),17);name.setTypeface(null,android.graphics.Typeface.BOLD);name.setPadding(0,0,0,host.dp(5));labels.addView(name);
        TextView detail=host.text(file.optString("detail"),13);host.appearance.apply(detail,Appearance.Tone.SECONDARY);detail.setPadding(0,0,0,0);labels.addView(detail);card.addView(labels,new LinearLayout.LayoutParams(0,-2,1));
        return card;
    }
    private void order(View view,int index){if(root.indexOfChild(view)!=index){root.removeView(view);root.addView(view,index);}}
    @Override public void suspend(){for(Item item:items.values()){item.releaseAudio();if(item.pdf!=null)item.pdf.suspend();}}
    @Override public void dispose(){disposed=true;for(Item item:items.values())item.dispose();items.clear();root.removeAllViews();}
    private final class Item {
        LinearLayout box;ImageView image;Bitmap bitmap;String data="",metadata="";MediaPlayer player;File audioFile;Button play;SeekBar seek;PdfPreview pdf;int generation;
        void play(JSONObject audio) {
            if(player!=null){if(player.isPlaying()){player.pause();play.setText("Play");}else{player.start();play.setText("Pause");tick();}return;}
            int token=++generation;play.setEnabled(false);
            host.workers.execute(()->{
                MediaPlayer prepared=null;File file=null;
                try {
                    byte[] bytes=Base64.decode(audio.getJSONObject("file").getString("data"),Base64.DEFAULT);if(bytes.length>1<<20)throw new IOException("Audio too large");
                    file=File.createTempFile("playback-",".audio",host.getCacheDir());try(FileOutputStream output=new FileOutputStream(file)){output.write(bytes);}
                    prepared=new MediaPlayer();prepared.setDataSource(file.getAbsolutePath());prepared.prepare();MediaPlayer ready=prepared;File local=file;
                    host.main.post(()->{
                        if(disposed || token!=generation){ready.release();local.delete();return;}player=ready;audioFile=local;play.setEnabled(true);play.setText("Pause");player.setOnCompletionListener(p->{play.setText("Play");seek.setProgress(0);});player.setOnErrorListener((p,what,extra)->{releaseAudio();return true;});player.start();tick();
                    });
                }catch(Exception e){if(prepared!=null)prepared.release();if(file!=null)file.delete();host.main.post(()->{if(token==generation && play!=null){play.setEnabled(true);play.setText("Audio unavailable");}});}
            });
        }
        void tick(){int token=generation;host.main.postDelayed(()->{if(token!=generation || player==null || disposed)return;try{seek.setProgress(player.getCurrentPosition());if(player.isPlaying())tick();}catch(Exception ignored){}},250);}
        void releaseAudio(){generation++;if(player!=null){player.release();player=null;}if(audioFile!=null){audioFile.delete();audioFile=null;}if(play!=null){play.setEnabled(true);play.setText("Play");}}
        void releasePdf(){if(pdf!=null){pdf.dispose();pdf=null;}}
        void dispose(){releaseAudio();releasePdf();if(bitmap!=null){if(image!=null)image.setImageDrawable(null);bitmap.recycle();bitmap=null;}}
    }
}
