package dev.sirin.worky;

import java.io.IOException;
import java.net.*;
import java.security.*;
import java.security.cert.CertificateException;
import java.security.cert.X509Certificate;
import java.util.*;
import javax.net.ssl.*;

// The QR identifies one desktop, independent of the LAN address or relay DNS.
// Never modify the system trust store or defaults for regular HTTPS connections.
final class Routes {
    final List<String> lan = new ArrayList<>();
    final String relay;
    private final String pin;
    private final SSLSocketFactory factory;
    private volatile String last="";
    private volatile long probe;
    private static Routes cached;
    private static String profile;

    static synchronized Routes load(String url) throws Exception {
        if(!url.equals(profile)){
            cached=new Routes(url);
            profile=url;
        }
        return cached;
    }
    static synchronized String path(){
        if(cached==null||cached.last.isEmpty())return "";
        return cached.last.equals(cached.relay)?"Relay":"직접 연결";
    }

    Routes(String url)throws Exception{
        String[] fields=url.split("\\|",-1);
        if(fields.length!=3||!fields[0].matches("worky:[a-f0-9]{64}"))throw new IOException("잘못된 PC 정보");
        pin=fields[0].substring(6);
        for(String ip:fields[1].split(",")){
            if(ip.isEmpty())continue;
            if(lan.size()>=6||!ip.matches("[0-9]{1,3}(\\.[0-9]{1,3}){3}"))throw new IOException("주소 확인");
            InetAddress address=InetAddress.getByName(ip);
            if(!ip.equals(address.getHostAddress())||!(address.isSiteLocalAddress()||
                ip.matches("100\\.(6[4-9]|[7-9]\\d|1[01]\\d|12[0-7])\\..+")))throw new IOException("사설 주소만 허용");
            lan.add("https://"+ip+":7464/api");
        }
        if(!fields[2].isEmpty()&&!fields[2].matches("(?=.{1,253}$)([a-z0-9][a-z0-9-]{0,62}\\.)+[a-z]{2,63}"))
            throw new IOException("Relay 주소 확인");
        relay=fields[2].isEmpty()?"":"https://"+fields[2]+":7465/api";
        if(relay.isEmpty()&&lan.isEmpty())throw new IOException("경로 없음");
        SSLContext ctx=SSLContext.getInstance("TLS");
        ctx.init(null,new TrustManager[]{new X509TrustManager(){
            public X509Certificate[] getAcceptedIssuers(){return new X509Certificate[0];}
            public void checkClientTrusted(X509Certificate[] chain,String auth)throws CertificateException{
                throw new CertificateException("No client certificates");
            }
            public void checkServerTrusted(X509Certificate[] chain,String auth)throws CertificateException{
                if(chain==null||chain.length==0||!matches(chain[0]))throw new CertificateException("다른 PC의 인증서입니다.");
            }
        }},null);
        factory=ctx.getSocketFactory();
    }
    private boolean matches(java.security.cert.Certificate cert){
        try{
            X509Certificate leaf=(X509Certificate)cert;
            leaf.checkValidity();
            byte[] hash=MessageDigest.getInstance("SHA-256").digest(leaf.getEncoded());
            StringBuilder value=new StringBuilder();
            for(byte b:hash)value.append(String.format(Locale.ROOT,"%02x",b&255));
            return pin.equals(value.toString());
        }catch(GeneralSecurityException e){return false;}
    }

    // Fail over only during connection setup. Never replay an uncertain write.
    HttpURLConnection connect(String token, int size)throws IOException{
        Set<String> candidates=new LinkedHashSet<>();
        String previous=last;
        if(!previous.isEmpty()&&(!previous.equals(relay)||System.nanoTime()<probe))candidates.add(previous);
        candidates.addAll(lan);
        if(!relay.isEmpty())candidates.add(relay);
        for(String url:candidates){
            HttpsURLConnection conn=(HttpsURLConnection)new URL(url).openConnection(Proxy.NO_PROXY);
            try{
                boolean remote=url.equals(relay);
                conn.setSSLSocketFactory(factory);
                conn.setHostnameVerifier((name,session)->{
                    try{return matches(session.getPeerCertificates()[0]);}
                    catch(SSLPeerUnverifiedException e){return false;}
                });
                conn.setConnectTimeout(remote?6000:950);
                conn.setReadTimeout(remote?8000:1500);
                conn.setInstanceFollowRedirects(false);
                conn.setRequestMethod("POST");
                conn.setRequestProperty("Authorization","Bearer "+token);
                conn.setRequestProperty("Content-Type","application/json");
                conn.setDoOutput(true);
                conn.setFixedLengthStreamingMode(size);
                conn.connect();
                conn.setReadTimeout(65000);
                if(remote&&(!previous.equals(relay)||System.nanoTime()>=probe))probe=System.nanoTime()+30000000000L;
                last=url;
                return conn;
            }catch(IOException e){conn.disconnect();}
        }
        throw new IOException("등록된 PC에 연결할 수 없습니다.");
    }
}
