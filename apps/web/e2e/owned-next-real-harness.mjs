import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {setTimeout as delay} from "node:timers/promises";
import {stripVTControlCharacters} from "node:util";

// Bind both actual servers directly to port zero. The Next CLI announces the
// bound port from server.address(); no reservation/release race and no probe of
// an unrelated process at a fixed port.
export async function startOwnedNext({api,readyPath,prefix="apg-real-web-"}){
 if(!/^http:\/\/127\.0\.0\.1:[1-9]\d*$/.test(api))throw Error("Loopback fixture origin required");
 const temp=mkdtempSync(join(tmpdir(),prefix));
 let web,proxy,closed=false,childError,childExited=false,childExit;
 const stop=async()=>{
  if(closed)return;
  closed=true;
  try{
   if(proxy?.listening){
    const done=new Promise((resolve,reject)=>proxy.close(error=>error?reject(error):resolve()));
    proxy.closeAllConnections();
    await done;
   }
  }finally{
   try{
    if(web&&!childExited){
     web.kill("SIGTERM");
     await Promise.race([childExit,delay(3000,undefined,{ref:false})]);
     if(!childExited){web.kill("SIGKILL");await childExit;}
    }
   }finally{rmSync(temp,{recursive:true,force:true});}
  }
 };
 try{
  const cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
  execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
  web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port","0"],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:["ignore","pipe","inherit"]});
  childExit=new Promise(resolve=>{
   web.once("error",error=>{childError=error;childExited=true;resolve();});
   web.once("exit",(code,signal)=>{childExited=true;childError=Error("Owned Next process exited: "+(code??signal));resolve();});
  });
  let origin="",line="";
  web.stdout.on("data",chunk=>{
   process.stdout.write(chunk);
   line+=chunk.toString();
   for(let end;(end=line.indexOf("\n"))!==-1;){
    const message=stripVTControlCharacters(line.slice(0,end));
    line=line.slice(end+1);
    const match=message.match(/^\s*- Local:\s+(http:\/\/127\.0\.0\.1:[1-9]\d*)\s*$/);
    if(match)origin=match[1];
   }
  });
  const deadline=Date.now()+20000;
  let ready=false;
  while(Date.now()<deadline){
   if(childExited)throw childError;
   if(origin){
    try{
     const response=await fetch(origin+readyPath,{signal:AbortSignal.timeout(1000)});
     await response.body?.cancel();
     if(response.ok){ready=true;break;}
    }catch{}
   }
   await Promise.race([delay(250),childExit]);
  }
  if(childExited)throw childError;
  if(!ready)throw Error("Owned Next process did not become ready");
  proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{
   const u=request(origin+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res);});
   u.on("error",()=>{if(!res.headersSent)res.writeHead(502);res.end();});
   req.pipe(u);
  });
  await new Promise((resolve,reject)=>{
   proxy.once("error",reject);
   proxy.listen(0,"127.0.0.1",()=>{proxy.removeListener("error",reject);resolve();});
  });
  if(childExited)throw childError;
  const bound=proxy.address();
  if(!bound||typeof bound==="string")throw Error("Owned TLS proxy did not bind");
  return {httpBase:origin,tlsBase:`https://127.0.0.1:${bound.port}`,close:stop};
 }catch(error){await stop();throw error;}
}
