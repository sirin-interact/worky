package dev.sirin.worky;
import dev.sirin.worky.bridge.R;

import android.app.*;
import android.appwidget.*;
import android.content.*;
import android.widget.RemoteViews;
import java.text.DateFormat;
import java.util.Date;

public final class Summary extends AppWidgetProvider {
    static PendingIntent open(Context c){
        return PendingIntent.getActivity(c,0,c.getPackageManager().getLaunchIntentForPackage(c.getPackageName()).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT);
    }
    static String text(int running,int waiting){
        return running<0?"연결 확인 필요":"진행 중 "+Math.max(0,running-waiting)+"  ·  답변 필요 "+waiting;
    }
    static void update(Context c,int running,int waiting){
        long now=System.currentTimeMillis();
        Connection.prefs(c).edit().putInt("running",running).putInt("waiting",waiting).putLong("stamp",now).apply();
        draw(c,running,waiting,now);
    }
    static void draw(Context c,int running,int waiting,long stamp){
        RemoteViews v=new RemoteViews(c.getPackageName(),R.layout.widget);
        v.setTextViewText(R.id.counts,text(running,waiting));
        v.setTextViewText(R.id.stamp,stamp==0?"탭하여 연결":"마지막 확인 "+DateFormat.getTimeInstance(DateFormat.SHORT).format(new Date(stamp)));
        v.setOnClickPendingIntent(R.id.widget,open(c));
        AppWidgetManager.getInstance(c).updateAppWidget(new ComponentName(c,Summary.class),v);
    }
    @Override public void onUpdate(Context c,AppWidgetManager manager,int[] ids){
        SharedPreferences p=Connection.prefs(c);
        draw(c,p.getInt("running",-1),p.getInt("waiting",0),p.getLong("stamp",0));
    }
}
