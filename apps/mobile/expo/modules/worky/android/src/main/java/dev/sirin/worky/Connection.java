package dev.sirin.worky;

import android.content.*;
import android.security.keystore.*;
import android.util.Base64;
import java.io.*;
import java.net.*;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import javax.crypto.*;
import javax.crypto.spec.GCMParameterSpec;

final class Connection {
    private static final String ALIAS="worky.mobile";
    static SharedPreferences prefs(Context c){return c.getSharedPreferences("host",Context.MODE_PRIVATE);}
    static String address(Context c){return prefs(c).getString("url","http://127.0.0.1:7463");}
    static synchronized SecretKey secret() throws Exception {
        KeyStore store=KeyStore.getInstance("AndroidKeyStore");
        store.load(null);
        if(store.containsAlias(ALIAS))return (SecretKey)store.getKey(ALIAS,null);
        KeyGenerator gen=KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES,"AndroidKeyStore");
        gen.init(new KeyGenParameterSpec.Builder(ALIAS,KeyProperties.PURPOSE_ENCRYPT|KeyProperties.PURPOSE_DECRYPT)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build());
        return gen.generateKey();
    }
    static synchronized void save(Context c,String url,String key) throws Exception {
        if(url.startsWith("worky:"))Routes.load(url);else endpoint(url);
        Cipher cipher=Cipher.getInstance("AES/GCM/NoPadding");
        cipher.init(Cipher.ENCRYPT_MODE,secret());
        cipher.updateAAD(url.getBytes(StandardCharsets.UTF_8));
        prefs(c).edit().putString("url",url).putString("iv",Base64.encodeToString(cipher.getIV(),2))
            .putString("token",Base64.encodeToString(cipher.doFinal(key.getBytes(StandardCharsets.UTF_8)),2)).apply();
    }
    static synchronized void forget(Context c){
        prefs(c).edit().clear().apply();
    }
    static synchronized String token(Context c) {
        SharedPreferences p=prefs(c);
        if(!p.contains("token"))return "";
        try{
            Cipher cipher=Cipher.getInstance("AES/GCM/NoPadding");
            cipher.init(Cipher.DECRYPT_MODE,secret(),new GCMParameterSpec(128,Base64.decode(p.getString("iv",""),2)));
            cipher.updateAAD(address(c).getBytes(StandardCharsets.UTF_8));
            return new String(cipher.doFinal(Base64.decode(p.getString("token",""),2)),StandardCharsets.UTF_8);
        }catch(Exception e){return "";}
    }
    static URL endpoint(String url)throws Exception{
        URI u=new URI(url);
        if(u.getHost()==null||u.getUserInfo()!=null||u.getQuery()!=null||u.getFragment()!=null||
           !("".equals(u.getPath())||"/".equals(u.getPath()))||
           !("https".equals(u.getScheme())||"http://127.0.0.1:7463".equals(url)))throw new IOException("PC 주소 확인");
        return u.resolve("/api").toURL();
    }
    static String post(String url,String key,String body)throws Exception{
        byte[] data=body.getBytes(StandardCharsets.UTF_8);
        boolean paired=url.startsWith("worky:");
        HttpURLConnection conn=paired?Routes.load(url).connect(key,data.length):(HttpURLConnection)endpoint(url).openConnection();
        try{
            if(!paired){
            conn.setConnectTimeout(8000);
            conn.setReadTimeout(60000);
            conn.setInstanceFollowRedirects(false);
            conn.setRequestMethod("POST");
            conn.setRequestProperty("Authorization","Bearer "+key);
            conn.setRequestProperty("Content-Type","application/json");
            conn.setDoOutput(true);
            conn.setFixedLengthStreamingMode(data.length);
            }
            try(OutputStream out=conn.getOutputStream()){out.write(data);}
            int code=conn.getResponseCode();
            if(code>=300&&code<400)throw new IOException("redirect");
            try(InputStream input=code>=400?conn.getErrorStream():conn.getInputStream()){
                ByteArrayOutputStream bytes=new ByteArrayOutputStream();
                byte[] buf=new byte[16384];int n;
                while(input!=null&&(n=input.read(buf))!=-1){
                    if(bytes.size()+n>12000000)throw new IOException("응답 용량 초과");
                    bytes.write(buf,0,n);
                }
                return code+":"+bytes.toString("UTF-8");
            }
        }finally{conn.disconnect();}
    }
}
