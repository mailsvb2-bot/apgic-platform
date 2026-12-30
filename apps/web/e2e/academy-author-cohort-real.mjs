import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";

const api=process.env.APGIC_ACADEMY_COHORT_ORIGIN,f=JSON.parse(process.env.APGIC_ACADEMY_COHORT_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const signed=(cookie,owner)=>async(path,body,expected=owner)=>{const response=await fetch(api+path,{method:body===undefined?"GET":"POST",headers:{Cookie:cookie,"Content-Type":"application/json","X-Academy-Identity":expected},body:body===undefined?undefined:JSON.stringify(body)});if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.json()};
const port=43397,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43398";
const temp=mkdtempSync(join(tmpdir(),"apg-cohort-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43398,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/academy")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 async function session(width,cookie,work){
  const c=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{const setCookie=async value=>{const split=value.indexOf("=");await c.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(cookie);
   await work(await c.newPage(),setCookie);
  }finally{await c.close()}
 }
 try{for(const width of [390,1440]){
  await session(width,f.author,async(p,setCookie)=>{
   await p.goto(tlsBase+"/academy?tab=courses&course_id="+f.course+"&version_id="+f.version);
   const form=p.getByRole("heading",{name:"Учебные потоки преподавателя"}).locator("..").locator("form");
   await form.waitFor();const label="Synthetic teacher group "+width;
   await form.getByLabel("Название потока").fill(label);
   const date=new Date(f.start);await form.getByLabel("Начало занятий").fill(new Date(date.getTime()-date.getTimezoneOffset()*60000).toISOString().slice(0,16));
   let writes=0,reads=0,requestID,dropRead=width===1440;
   await p.route(url=>url.pathname==="/v1/academy/versions/"+f.version+"/cohorts/confirmed-owner",async route=>{
    const req=route.request();assert.equal(req.headers()["x-academy-identity"],f.authorID);
    if(req.method()==="POST"){writes++;requestID=req.headers()["idempotency-key"];assert.ok(requestID);const committed=await route.fetch();assert.ok(committed.ok());await route.abort();}
    else {reads++;assert.equal(new URL(req.url()).searchParams.get("request_id"),requestID);if(dropRead){dropRead=false;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}});}else await route.continue();}
   });
   await form.getByRole("button",{name:"Создать поток",exact:true}).click();
   if(width===1440){await form.getByRole("button",{name:"Проверить создание потока"}).click();}
   await p.getByText("Учебный поток создан и подтверждён сервером.",{exact:true}).waitFor();assert.equal(writes,1);assert.equal(reads,width===1440?2:1);
   await p.getByText(label+": 0 из 20 мест",{exact:true}).waitFor();
   await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await p.getByText(label+": 0 из 20 мест",{exact:true}).waitFor({state:"detached"});
  });console.log("REAL_WEB_AUTHOR_COHORT_LOST_ACK_OK",width);
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
