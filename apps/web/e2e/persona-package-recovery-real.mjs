// Isolated real signed HTTP + production Next + synthetic connector. No external navigation.
import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {listNativePersonas,readNativeActivePersona} from "../../mobile/src/mobile-persona-client.ts";

const api=process.env.APGIC_PERSONA_RECOVERY_TEST_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_PERSONA_RECOVERY_TEST_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
assert.match(fixture.identity,/^[0-9a-f-]{36}$/);
const base="http://127.0.0.1:48928",tls="https://127.0.0.1:48929";
const temp=mkdtempSync(join(tmpdir(),"apg-persona-browser-"));
const cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{
 const upstream=request(base+req.url,{method:req.method,headers:req.headers},result=>{res.writeHead(result.statusCode??502,result.headers);result.pipe(res)});
 upstream.on("error",()=>{res.writeHead(502);res.end()});req.pipe(upstream);
});
await new Promise(resolve=>proxy.listen(48929,"127.0.0.1",resolve));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port","48928"],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
const signed = cookie => (url,init={}) => fetch(url,{...init,headers:{...(init.headers||{}),Cookie:cookie}});
async function setCookie(context,value){
 const split=value.indexOf("=");
 await context.clearCookies();
 await context.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tls,secure:true,httpOnly:true,sameSite:"Lax"}]);
}
try{
 let ready=false;
 for(let i=0;i<80;i++){try{if((await fetch(base+"/avatar")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const [index,viewport] of [{width:1440,height:900},{width:390,height:844}].entries()){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try {
   await context.route("**/*",route=>new URL(route.request().url()).hostname==="127.0.0.1"?route.continue():route.abort());
   await setCookie(context,fixture.owner_cookie);
   const page=await context.newPage();
   const start=page.getByRole("button",{name:"Начать и использовать 1 ИИ-сессию"});
   const end=page.getByRole("button",{name:"Завершить и очистить разговор"});
   let starts=0,actualSession="";
   let acknowledge; const lostAcknowledgement=new Promise(resolve=>{acknowledge=resolve});
   await page.route("**/v1/avatar-sessions",async route=>{
     if(route.request().method()!=="POST")return route.continue();
     starts++;
     const actual=await route.fetch();
     assert.equal(actual.status(),201);
     const result=await actual.json();
     actualSession=result.session.session_id;
     await route.abort(); // simulate only lost acknowledgement after actual committed write
     acknowledge();
   });
   await page.goto(tls+"/avatar");
   const catalog=await listNativePersonas(api,signed(fixture.owner_cookie));
   assert.equal(catalog.admission.identity_id,fixture.identity);
   assert.equal(catalog.admission.available_units,3-index);
   await start.click();
   await page.getByRole("button",{name:"Проверить начатую сессию"}).waitFor();
   await lostAcknowledgement;
   const beforeReload=await readNativeActivePersona(api,signed(fixture.owner_cookie),fixture.identity);
   assert.equal(beforeReload?.session_id,actualSession,"write must be committed before simulating reload");
   await page.reload();
   await end.waitFor();
   assert.equal(starts,1);
   const native=await readNativeActivePersona(api,signed(fixture.owner_cookie),fixture.identity);
   assert.equal(native.session_id,actualSession);
   assert.equal((await listNativePersonas(api,signed(fixture.owner_cookie))).admission.available_units,2-index);
   await assert.rejects(readNativeActivePersona(api,signed(fixture.foreign_cookie),fixture.identity));
   await setCookie(context,fixture.foreign_cookie);
   await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await end.waitFor({state:"detached"});
   await setCookie(context,fixture.owner_cookie);
   await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await end.waitFor();
   await end.click();
   await end.waitFor({state:"detached"});
   assert.equal(await readNativeActivePersona(api,signed(fixture.owner_cookie),fixture.identity),null);
   assert.equal(starts,1);
   console.log("REAL_SIGNED_PERSONA_PACKAGE_BROWSER_OK",viewport.width,actualSession);
  }finally{await context.close()}
 }
 }finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(resolve=>web.once("exit",resolve));await new Promise(resolve=>proxy.close(resolve));rmSync(temp,{recursive:true,force:true})}
