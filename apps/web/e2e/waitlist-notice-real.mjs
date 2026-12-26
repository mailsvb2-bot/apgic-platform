import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readPersonalSessionJSON} from "../../mobile/src/client-personal-session.ts";
import {validEntries,waitlistNoticeText} from "../../../packages/contracts/src/client-waitlist.ts";
const api=process.env.APGIC_WAITLIST_NOTICE_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_WAITLIST_NOTICE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=async(actor,identity)=>{
 const res=await readPersonalSessionJSON({baseURL:api,sessionCookie:actor},"/v1/client/waitlist",{headers:{"X-Waitlist-Identity":identity}},()=>true);
 assert.equal(res.status,200);assert.equal(validEntries(res.value,identity),true);return res.value;
};
const owner=await native(fixture.owner,fixture.ownerID),foreign=await native(fixture.foreign,fixture.foreignID);
assert.equal(owner.entries[0].request.availability_notice.notice_id,fixture.intent);
assert.equal(owner.entries[0].status,"AVAILABLE");
assert.match(waitlistNoticeText(owner.entries[0]),/доставка не подтверждена/);
assert.equal(foreign.entries.length,0);
console.log("REAL_SIGNED_NATIVE_WAITLIST_NOTICE_OK");
const port=43381,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43382";
const temp=mkdtempSync(join(tmpdir(),"apg-waitlist-notice-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u);});
await new Promise(r=>proxy.listen(43382,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);};
   await setCookie(fixture.owner);
   const page=await context.newPage();await page.goto(tlsBase+"/personal");
   const panel=page.getByRole("region",{name:"Лист ожидания"});
   await panel.getByText("Есть подходящее время. Проверьте актуальные предложения.",{exact:true}).waitFor();
   await panel.getByText(/почтовым сервисом; доставка не подтверждена/).waitFor();
   assert.equal(await panel.getByRole("button",{name:/Принять время/}).count(),1);
   await setCookie(fixture.foreign);
   await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await panel.getByText("Нет запросов ожидания.",{exact:true}).waitFor();
   assert.equal(await panel.getByText(/почтовым сервисом/).count(),0);
   assert.equal(await panel.getByRole("button",{name:/Принять время/}).count(),0);
   console.log("REAL_SIGNED_WEB_WAITLIST_NOTICE_OK",viewport.width);
  }finally{await context.close();}
 }
 }finally{await browser.close();}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true});}
