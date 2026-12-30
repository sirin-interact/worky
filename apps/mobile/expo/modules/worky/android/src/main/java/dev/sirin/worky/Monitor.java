package dev.sirin.worky;
import dev.sirin.worky.bridge.R;

import android.app.*;
import android.content.*;
import android.os.*;
import java.util.concurrent.*;
import org.json.JSONObject;

public final class Monitor extends Service {
    static volatile boolean started;
    // A send may outlive the foreground activity. Start the service while the
    // activity is visible and ignore idle samples taken before the send settled.
    private static int pendingSends,acceptedRunning;
    private static long generation,epoch;
    static synchronized long beginSend(Context ctx) {
        pendingSends++;
        generation++;
        try {
            ctx.startForegroundService(new Intent(ctx,Monitor.class));
            return epoch;
        } catch (RuntimeException e) {
            pendingSends--;
            throw e;
        }
    }
    static synchronized void endSend(long ticket,int accepted){
        if(ticket!=epoch)return;
        pendingSends--;
        acceptedRunning=Math.max(acceptedRunning,accepted);
        generation++;
    }
    static synchronized void cancelSends(){
        epoch++;
        generation++;
        pendingSends=acceptedRunning=0;
    }
    private static synchronized long sample(){return generation;}
    private synchronized static boolean canStop(long observed){
        return pendingSends==0 && observed==generation;
    }
    private final ScheduledExecutorService worker=Executors.newSingleThreadScheduledExecutor();
    private NotificationManager manager;
    private int active,waiting,errors;
    private Notification make(String title,String text,boolean live){
        Notification.Builder b=new Notification.Builder(this,live?"live":"events")
            .setContentTitle(title).setContentText(text).setContentIntent(Summary.open(this))
            .setSmallIcon(R.drawable.status).setOnlyAlertOnce(live).setOngoing(live)
            .setVisibility(Notification.VISIBILITY_PRIVATE).setAutoCancel(!live);
        if(live&&Build.VERSION.SDK_INT>=36){
            Bundle extras=new Bundle();
            // Public Notification.EXTRA_REQUEST_PROMOTED_ONGOING key, absent in the 36.0 stubs.
            extras.putBoolean("android.requestPromotedOngoing",true);
            b.addExtras(extras).setShortCriticalText("작업 "+active);
        }
        return b.build();
    }
    @Override public int onStartCommand(Intent intent,int flags,int startId){
        if(started)return START_NOT_STICKY;
        started=true;
        manager=getSystemService(NotificationManager.class);
        manager.createNotificationChannel(new NotificationChannel("live","작업 진행 현황",NotificationManager.IMPORTANCE_LOW));
        manager.createNotificationChannel(new NotificationChannel("events","완료와 답변 요청",NotificationManager.IMPORTANCE_DEFAULT));
        active=intent.getIntExtra("running",0);
        waiting=intent.getIntExtra("waiting",0);
        startForeground(11,make("Worky",Summary.text(active,waiting),true));
        if(waiting>0)manager.notify(12,make("Worky · 답변 필요","PC에서 확인 요청이 도착했어요.",false));
        worker.scheduleWithFixedDelay(this::poll,1,5,TimeUnit.SECONDS);
        return START_NOT_STICKY;
    }
    private void poll(){
        long observed=sample();
        String address,key;
        synchronized(Connection.class){
            address=Connection.address(this);
            key=Connection.token(this);
        }
        if(key.isEmpty()){stopSelf();return;}
        try{
            String result=Connection.post(address,key,"{\"op\":\"status\"}");
            if(!result.startsWith("200:"))throw new IllegalStateException();
            JSONObject data=new JSONObject(result.substring(4));
            int next=data.getInt("running"),asks=data.getInt("waiting");
            synchronized(Connection.class){
                if(worker.isShutdown()||!key.equals(Connection.token(this)))return;
                synchronized(Monitor.class){
                    if(!canStop(observed))return;
                    // A fast job can finish before the first service poll. Consume
                    // the native acknowledgement once, even if JS was suspended.
                    active=Math.max(active,acceptedRunning);
                    acceptedRunning=0;
                    update(next,asks);
                }
            }
        }catch(Exception e){
            synchronized(Connection.class){
                if(worker.isShutdown()||!key.equals(Connection.token(this)))return;
                synchronized(Monitor.class){
                    if(++errors>=3&&canStop(observed)){acceptedRunning=0;Summary.update(this,-1,0);stopSelf();}
                }
            }
        }
    }
    private void update(int next,int asks){
        errors=0;
        if(asks>waiting)manager.notify(12,make("Worky · 답변 필요","대화에서 요청을 확인하세요.",false));
        if(asks==0)manager.cancel(12);
        if(next<active)manager.notify(13,make("Worky · 작업 종료","대화에서 결과를 확인하세요.",false));
        active=next;waiting=asks;
        Summary.update(this,next,asks);
        if(active==0){stopSelf();return;}
        manager.notify(11,make("Worky",Summary.text(next,asks),true));
    }
    @Override public void onDestroy(){started=false;worker.shutdownNow();stopForeground(STOP_FOREGROUND_REMOVE);super.onDestroy();}
    @Override public IBinder onBind(Intent i){return null;}
}
