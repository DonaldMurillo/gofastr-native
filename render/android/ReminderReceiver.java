package dev.gofastr.nativeui;

import android.app.*;
import android.content.*;
import android.net.Uri;
import android.os.Build;
import org.json.JSONObject;
import java.net.URI;
import java.util.Map;

/** App-scoped local reminders. Inexact alarms need no special alarm permission. */
public final class ReminderReceiver extends BroadcastReceiver {
    private static final String CHANNEL="gofastr.reminders";
    private static final int MAX_PENDING = 64;
    private static SharedPreferences store(Context context){return context.getSharedPreferences("gofastr.reminders",Context.MODE_PRIVATE);}
    private static PendingIntent pending(Context context,String id,int flags) {
        Intent intent=new Intent(context,ReminderReceiver.class).setAction("gofastr.reminder").setData(new Uri.Builder().scheme("gofastr-reminder").authority(context.getPackageName()).appendPath(id).build());
        return PendingIntent.getBroadcast(context,0,intent,flags|PendingIntent.FLAG_IMMUTABLE);
    }
    static boolean exists(Context context,String id){return store(context).contains(id);}

    static boolean notificationsEnabled(Context context) {
        NotificationManager manager = (NotificationManager) context.getSystemService(Context.NOTIFICATION_SERVICE);
        if (!manager.areNotificationsEnabled()) return false;
        NotificationChannel channel = Build.VERSION.SDK_INT >= 26 ? manager.getNotificationChannel(CHANNEL) : null;
        return channel == null || channel.getImportance() != NotificationManager.IMPORTANCE_NONE;
    }

    static boolean schedule(Context context,JSONObject request,long when) throws Exception {
        SharedPreferences reminders = store(context);
        String id = request.getString("identifier");
        String previous = reminders.getString(id, null);
        if (previous == null && reminders.getAll().size() >= MAX_PENDING) return false;
        JSONObject stored = JSON.copy(request);
        stored.put("when", when);
        if (!reminders.edit().putString(id, stored.toString()).commit()) throw new IllegalStateException("Cannot store reminder");
        try { arm(context, id, when); }
        catch (RuntimeException failure) {
            reminders.edit().putString(id, previous).commit();
            throw failure;
        }
        return true;
    }
    private static void arm(Context context,String id,long when){((AlarmManager)context.getSystemService(Context.ALARM_SERVICE)).setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP,when,pending(context,id,PendingIntent.FLAG_UPDATE_CURRENT));}
    static void cancel(Context context,String id) {
        SharedPreferences reminders = store(context);
        if (reminders.contains(id) && !reminders.edit().remove(id).commit()) throw new IllegalStateException("Cannot remove reminder");
        PendingIntent pending = pending(context, id, PendingIntent.FLAG_NO_CREATE);
        if (pending != null) {
            ((AlarmManager)context.getSystemService(Context.ALARM_SERVICE)).cancel(pending);
            pending.cancel();
        }
        ((NotificationManager)context.getSystemService(Context.NOTIFICATION_SERVICE)).cancel(id, 1);
    }

    /** Returns only a local route from the notification tap intent. */
    public static String tapRoute(Context context, Intent intent) {
        if (intent == null || !intent.getBooleanExtra("gofastr.reminder", false)) return null;
        Uri data = intent.getData();
        if (data == null || !"gofastr-reminder".equals(data.getScheme()) ||
                !context.getPackageName().equals(data.getAuthority())) return null;
        String route = intent.getStringExtra("route");
        if (route == null || route.length() > 4096 || !route.startsWith("/") || route.startsWith("//")) return null;
        try {
            URI parsed = URI.create(route);
            if (parsed.isAbsolute() || parsed.getRawAuthority() != null || parsed.getRawFragment() != null) return null;
            return parsed.toASCIIString();
        } catch (IllegalArgumentException invalid) { return null; }
    }
    @Override public void onReceive(Context context,Intent intent) {
        if(Intent.ACTION_BOOT_COMPLETED.equals(intent.getAction()) || Intent.ACTION_MY_PACKAGE_REPLACED.equals(intent.getAction())) {
            for(Map.Entry<String,?> entry:store(context).getAll().entrySet())try{JSONObject saved=new JSONObject((String)entry.getValue());long when=saved.getLong("when");if(when>System.currentTimeMillis())arm(context,entry.getKey(),when);else store(context).edit().remove(entry.getKey()).apply();}catch(Exception ignored){}
            return;
        }
        if(intent.getData()==null)return;String id=intent.getData().getLastPathSegment();String value=store(context).getString(id,"");if(value.isEmpty())return;
        try {
            JSONObject request=new JSONObject(value);
            if (request.getLong("when") > System.currentTimeMillis()) return;
            store(context).edit().remove(id).apply();
            if (Reminders.needsPermission(context) || !notificationsEnabled(context)) return;
            NotificationManager manager=(NotificationManager)context.getSystemService(Context.NOTIFICATION_SERVICE);
            if(Build.VERSION.SDK_INT>=26)manager.createNotificationChannel(new NotificationChannel(CHANNEL,"Reminders",NotificationManager.IMPORTANCE_DEFAULT));
            Intent launch=context.getPackageManager().getLaunchIntentForPackage(context.getPackageName());if(launch==null)return;
            launch.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK|Intent.FLAG_ACTIVITY_SINGLE_TOP|Intent.FLAG_ACTIVITY_CLEAR_TOP).setData(new Uri.Builder().scheme("gofastr-reminder").authority(context.getPackageName()).appendPath(id).build()).putExtra("gofastr.reminder",true).putExtra("route",request.optString("route"));
            PendingIntent tap=PendingIntent.getActivity(context,0,launch,PendingIntent.FLAG_UPDATE_CURRENT|PendingIntent.FLAG_IMMUTABLE);
            Notification.Builder builder=Build.VERSION.SDK_INT>=26?new Notification.Builder(context,CHANNEL):new Notification.Builder(context);
            builder.setSmallIcon(android.R.drawable.ic_popup_reminder).setContentTitle(request.optString("title")).setContentText(request.optString("body")).setStyle(new Notification.BigTextStyle().bigText(request.optString("body"))).setAutoCancel(true).setContentIntent(tap);
            manager.notify(id,1,builder.build());
        }catch(Exception e){android.util.Log.e("gofastr-native","reminder delivery failed",e);}
    }
}
