package dev.sirin.worky;

import java.io.*;
import java.util.*;
import java.net.*;
import javax.imageio.ImageIO;
import com.google.zxing.*;
import com.google.zxing.common.HybridBinarizer;
import com.google.zxing.qrcode.QRCodeReader;

// JVM integration probe: decode the rendered PNG, then exercise the actual phone
// TLS setup against loopback. All credentials stay inside the temporary test.
public class PairProbe {
    public static void main(String[] args) throws Exception {
        BufferedReader in=new BufferedReader(new InputStreamReader(System.in));
        String png=in.readLine();
        var image=ImageIO.read(new ByteArrayInputStream(Base64.getDecoder().decode(png)));
        int w=image.getWidth(),h=image.getHeight();
        var luminance=new RGBLuminanceSource(w,h,image.getRGB(0,0,w,h,null,0,w));
        String link=new QRCodeReader().decode(new BinaryBitmap(new HybridBinarizer(luminance))).getText();
        if(!link.equals(in.readLine()))throw new AssertionError("Incorrect QR");
        String profile=in.readLine();
        String token=in.readLine();
        String endpoint="https://127.0.0.1:"+args[0]+"/api";
        Routes invalid=new Routes("worky:"+"0".repeat(64)+"|192.168.1.3|");
        invalid.lan.set(0,endpoint);
        try{
            invalid.connect(token,10);
            throw new AssertionError("Wrong pin accepted");
        }catch(IOException expected){}
        Routes routes=new Routes(profile);
        routes.lan.clear();
        routes.lan.add("https://127.0.0.1:1/api");
        routes.lan.add(endpoint);
        byte[] data="{\"op\":\"pair\",\"model\":\"JVM test\"}".getBytes("UTF-8");
        HttpURLConnection conn=routes.connect(token,data.length);
        try(OutputStream out=conn.getOutputStream()){out.write(data);}
        if(conn.getResponseCode()!=200)throw new AssertionError("Pair failed");
        conn.disconnect();
        System.out.println("QR decode, pin mismatch, fallback and HTTPS pairing passed");
    }
}
