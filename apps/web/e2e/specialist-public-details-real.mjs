import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
const api=process.env.APGIC_DETAILS_TEST_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_DETAILS_TEST_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const port=43392,tlsPort=43393,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:"+tlsPort;
const dir=mkdtempSync(join(tmpdir(),"apg-details-tls-")),cert=join(dir,"cert.pem"),key=join(dir,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(tlsPort,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/specialist")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(fixture.cookie);const page=await context.newPage();await page.goto(tlsBase+"/specialist");
   await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"О себе"}).click();
   const title=page.getByLabel("Короткое профессиональное описание");await title.waitFor();
   let writes=0,lose=true;
   await page.route("**/v1/specialist/public-details/confirmed-owner",async r=>{
    if(r.request().method()==="PUT"){writes++;if(lose){lose=false;const response=await r.fetch();assert.equal(response.status(),200);return r.abort("connectionreset");}}
    return r.continue();
   });
   await title.fill("Браузер "+width);await page.getByRole("button",{name:"Сохранить описание"}).click();
   await page.getByText("Описание сохранено и повторно загружено с сервера.",{exact:false}).waitFor();assert.equal(writes,1);
   const endpoint=api+"/v1/specialist/public-details/confirmed-owner",headers={Cookie:fixture.cookie,"X-Specialist-Details-Identity":fixture.owner,"Content-Type":"application/json"};
   const stored=await (await fetch(endpoint,{headers})).json();assert.equal(stored.details.headline,"Браузер "+width);
   await title.fill("Черновик "+width);
   const external=await fetch(endpoint,{method:"PUT",headers,body:JSON.stringify({expected:{profile_id:stored.profile_id,revision:stored.revision},details:{...stored.details,headline:"Другое устройство "+width}})});assert.equal(external.status,200);
   await page.getByRole("button",{name:"Сохранить описание"}).click();await page.getByRole("region",{name:"Актуальная анкета на сервере"}).waitFor();
   assert.equal(await title.inputValue(),"Черновик "+width);assert.equal(writes,1);
   await page.getByRole("button",{name:"Оставить мой черновик"}).click();assert.equal(writes,1);
   await page.getByRole("button",{name:"Сохранить описание"}).click();await page.getByText("Описание сохранено и повторно загружено с сервера.",{exact:false}).waitFor();assert.equal(writes,2);
   const final=await (await fetch(endpoint,{headers})).json();assert.equal(final.details.headline,"Черновик "+width);
   await setCookie(fixture.foreignCookie);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await title.waitFor({state:"detached"});assert.equal(await page.getByRole("button",{name:"Сохранить описание"}).count(),0);
   console.log("REAL_SIGNED_SPECIALIST_DETAILS_LOST_ACK_CONFLICT_SWITCH_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(dir,{recursive:true,force:true})}
