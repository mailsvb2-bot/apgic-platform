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
import {readVerifiedFeedback} from "../../../packages/contracts/src/verified-specialist-feedback.ts";
const api=process.env.APGIC_FEEDBACK_TEST_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_FEEDBACK_TEST_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=actor=>(path,method,identity,body)=>readPersonalSessionJSON({baseURL:api,sessionCookie:actor},path,{method,headers:{...(identity?{"X-Feedback-Identity":identity}:{}),...(body?{"Content-Type":"application/json"}:{})},...(body?{body}:{})},()=>true);
const before=await readVerifiedFeedback(native(fixture.owner),fixture.bookingID,()=>true,fixture.ownerID);
assert.equal(before.eligible,true);assert.equal(before.feedback,undefined);
await assert.rejects(readVerifiedFeedback(native(fixture.foreign),fixture.bookingID,()=>true,fixture.foreignID),/FEEDBACK_NOT_AVAILABLE/);
const port=43383,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43384";
const temp=mkdtempSync(join(tmpdir(),"apg-feedback-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u);});
await new Promise(r=>proxy.listen(43384,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 let writes=0;
 try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);};
   await setCookie(fixture.owner);
   const page=await context.newPage();
   await page.route("**/v1/specialist-feedback",async route=>{
    if(route.request().method()!=="POST")return route.continue();
    writes++;assert.equal(route.request().postDataJSON().rating,4);
    const actual=await route.fetch();assert.equal(actual.status(),201);
    // Drop the acknowledgement after the actual committed response.
    await route.abort("failed");
   });
   await page.goto(tlsBase+"/bookings/"+fixture.bookingID);
   await page.getByRole("button",{name:"Проверить результат консультации"}).click();
   const panel=page.getByRole("region",{name:"Оценка завершённой консультации"});
   if(viewport.width===1440){
    await panel.getByLabel("Оцените проведённую консультацию").selectOption("4");
    await panel.getByRole("button",{name:"Отправить подтверждённую оценку"}).click();
   }
   await panel.getByText("Ваша сохранённая оценка: 4 из 5.").waitFor();
   await panel.getByText(/Она появится в рейтинге только после независимой проверки/).waitFor();
   assert.equal(await panel.getByRole("button",{name:"Отправить подтверждённую оценку"}).count(),0);
   await setCookie(fixture.foreign);
   await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await panel.waitFor({state:"detached"});
   assert.equal(await page.getByText("Ваша сохранённая оценка: 4 из 5.").count(),0);
   console.log("REAL_SIGNED_WEB_VERIFIED_FEEDBACK_OK",viewport.width);
  }finally{await context.close();}
 }
 assert.equal(writes,1);
 }finally{await browser.close();}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true});}
const after=await readVerifiedFeedback(native(fixture.owner),fixture.bookingID,()=>true,fixture.ownerID);
assert.equal(after.feedback.rating,4);assert.equal(after.feedback.state,"PENDING");assert.equal(after.eligible,false);
console.log("REAL_SIGNED_NATIVE_VERIFIED_FEEDBACK_OK");
