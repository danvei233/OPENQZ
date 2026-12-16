using System;
using System.Diagnostics;
using System.Drawing;
using System.Drawing.Imaging;
using System.IO;
using System.IO.Pipes;
using System.Linq;
using System.Runtime.InteropServices;
using System.Security.AccessControl;
using System.Security.Principal;
using System.Text;
using System.Web.Script.Serialization;

// Runs alongside Argus in the interactive session. The controller reads only
// this application's client area; input is addressed to its HWND.
class WindowBridge {
    const string Exe = @"C:\Program Files\OpenQZ\Argus\argus.exe";
    [StructLayout(LayoutKind.Sequential)] struct Rect { public int left,top,right,bottom; }
    [StructLayout(LayoutKind.Sequential)] struct Point { public int x,y; }
    [DllImport("user32.dll")] static extern bool GetClientRect(IntPtr h,out Rect r);
    [DllImport("user32.dll")] static extern bool PrintWindow(IntPtr h,IntPtr dc,uint flags);
    [DllImport("user32.dll")] static extern bool PostMessage(IntPtr h,uint msg,IntPtr w,IntPtr l);
    [DllImport("user32.dll")] static extern bool ClientToScreen(IntPtr h,ref Point p);
    [DllImport("user32.dll")] static extern bool SetProcessDPIAware();
    [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h,out uint pid);
    [DllImport("user32.dll")] static extern bool IsIconic(IntPtr h);
    [DllImport("user32.dll")] static extern bool ShowWindowAsync(IntPtr h,int command);
    [DllImport("user32.dll")] static extern uint MapVirtualKey(uint code,uint map);
    public class Request { public string type; public int x,y,delta,key; public string text; }
    static readonly JavaScriptSerializer Json=new JavaScriptSerializer { MaxJsonLength=2<<20 };
    static readonly int Session=Process.GetCurrentProcess().SessionId;
    static Process app;
    static IntPtr Window() {
        if(app==null || app.HasExited) {
            app=Process.GetProcessesByName("argus").FirstOrDefault(p=>{
                try{return p.SessionId==Session && String.Equals(p.MainModule.FileName,Exe,StringComparison.OrdinalIgnoreCase);}catch{return false;}
            }) ?? Process.Start(new ProcessStartInfo(Exe){WorkingDirectory=Path.GetDirectoryName(Exe)});
        }
        app.Refresh(); var h=app.MainWindowHandle; uint pid;
        if(h==IntPtr.Zero || GetWindowThreadProcessId(h,out pid)==0 || pid!=app.Id)throw new Exception("Argus 正在打开窗口");
        if(IsIconic(h))ShowWindowAsync(h,9);
        return h;
    }
    static IntPtr Pack(int x,int y){return (IntPtr)((x&65535)|((y&65535)<<16));}
    static void Send(IntPtr h,uint msg,int w,IntPtr l){if(!PostMessage(h,msg,(IntPtr)w,l))throw new Exception("Argus 未接受输入");}
    static object Handle(Request q) {
        var h=Window();Rect r;if(!GetClientRect(h,out r)||r.right<1||r.bottom<1||r.right>8192||r.bottom>8192)throw new Exception("Argus 窗口尺寸无效");
        if(q.type=="frame"){
            using(var bmp=new Bitmap(r.right,r.bottom,PixelFormat.Format24bppRgb)){
                using(var g=Graphics.FromImage(bmp)){var dc=g.GetHdc();try{if(!PrintWindow(h,dc,3))throw new Exception("Argus 窗口采集失败");}finally{g.ReleaseHdc(dc);}}
                using(var buf=new MemoryStream()){
                    bmp.Save(buf,ImageFormat.Png);
                    if(buf.Length>900000){buf.SetLength(0);bmp.Save(buf,ImageFormat.Jpeg);}
                    if(buf.Length>1200000)throw new Exception("Argus 窗口图像过大");
                    var b=buf.ToArray();return new {width=r.right,height=r.bottom,image="data:image/"+(b[0]==137?"png":"jpeg")+";base64,"+Convert.ToBase64String(b)};
                }
            }
        }
        if(q.type=="key"){
            if(!new[]{8,9,13,27,32,33,34,35,36,37,38,39,40,46,116}.Contains(q.key))throw new Exception("未知按键");
            int lp=1|((int)MapVirtualKey((uint)q.key,0)<<16);Send(h,256,q.key,(IntPtr)lp);Send(h,257,q.key,(IntPtr)(lp|unchecked((int)0xc0000000))); 
        } else if(q.type=="text"){
            if(q.text==null||q.text.Length>128||q.text.Any(Char.IsControl))throw new Exception("文本无效");
            foreach(char ch in q.text)Send(h,258,ch,(IntPtr)1);
        } else {
            if(q.x<0||q.x>=r.right||q.y<0||q.y>=r.bottom)throw new Exception("坐标超出窗口");
            var p=Pack(q.x,q.y);
            switch(q.type){
                case "down":Send(h,513,1,p);break;case "up":Send(h,514,0,p);break;
                case "drag":Send(h,512,1,p);break;case "right":Send(h,516,2,p);Send(h,517,0,p);break;
                case "double":Send(h,515,1,p);Send(h,514,0,p);break;
                case "wheel":var pt=new Point{x=q.x,y=q.y};ClientToScreen(h,ref pt);Send(h,522,Math.Sign(q.delta)*120<<16,Pack(pt.x,pt.y));break;
                default:throw new Exception("未知操作");
            }
        }
        return new {ok=true};
    }
    static void Main(){
        SetProcessDPIAware();var acl=new PipeSecurity();
        foreach(var id in new[]{WellKnownSidType.LocalSystemSid,WellKnownSidType.BuiltinAdministratorsSid})acl.AddAccessRule(new PipeAccessRule(new SecurityIdentifier(id,null),PipeAccessRights.FullControl,AccessControlType.Allow));
        acl.AddAccessRule(new PipeAccessRule(new SecurityIdentifier(WellKnownSidType.NetworkSid,null),PipeAccessRights.FullControl,AccessControlType.Deny));
        while(true)using(var pipe=new NamedPipeServerStream("OpenQZ.Argus.1",PipeDirection.InOut,1,PipeTransmissionMode.Byte,PipeOptions.None,4096,65536,acl)){
            pipe.WaitForConnection();
            try{using(var rd=new StreamReader(pipe,Encoding.UTF8,false,1024,true))using(var wr=new StreamWriter(pipe,new UTF8Encoding(false),4096,true)){
                var line=rd.ReadLine();if(line==null||line.Length>4096)continue;
                object answer;try{answer=Handle(Json.Deserialize<Request>(line));}catch(Exception e){answer=new {error=e.Message};}
                wr.WriteLine(Json.Serialize(answer));wr.Flush();
            }}catch(IOException){}
        }
    }
}
