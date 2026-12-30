import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium,expect} from "@playwright/test";

const api=process.env.APGIC_ACADEMY_POLICY_ORIGIN,f=JSON.parse(process.env.APGIC_ACADEMY_POLICY_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const signed=(cookie,owner)=>async(path,body,expected=owner)=>{const response=await fetch(api+path,{method:body===undefined?"GET":"POST",headers:{Cookie:cookie,"Content-Type":"application/json","X-Academy-Identity":expected},body:body===undefined?undefined:JSON.stringify(body)});if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.json()};
const port=43399,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43400";
const temp=mkdtempSync(join(tmpdir(),"apg-policy-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43400,"127.0.0.1",r));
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
 const path="/v1/academy/lessons/"+f.lesson+"/policy/confirmed-owner",direct=signed(f.author,f.authorID);
 try{for(const width of [390,1440]){
  await session(width,f.author,async(p,setCookie)=>{
   await p.goto(tlsBase+"/academy?tab=courses&course_id="+f.course+"&version_id="+f.version);
   await p.getByText("Расписание и ограничения уроков",{exact:true}).click();
   const panel=p.getByRole("group",{name:"Расписание и лимиты уроков"}),max=panel.getByLabel("Максимум попыток"),release=panel.getByLabel("Открыть урок");
   const before=await direct(path,undefined);await expect(max).toHaveValue(String(before.max_attempts));
   assert.ok(await release.inputValue());let writes=0,reads=0,dropRead=width===1440;
   const routeMatch=u=>u.pathname===path;await p.route(routeMatch,async route=>{
    const req=route.request();assert.equal(req.headers()["x-academy-identity"],f.authorID);
    if(req.method()==="POST"){writes++;const committed=await route.fetch();assert.ok(committed.ok());await route.abort();}
    else{reads++;if(dropRead){dropRead=false;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}});}else await route.continue();}
   });
   const desired=before.max_attempts+1;await max.fill(String(desired));await panel.getByRole("button",{name:"Сохранить правила экзамена"}).click();
   if(width===1440)await panel.getByRole("button",{name:"Проверить сохранённые правила"}).click();
   await p.getByText("Ограничения экзамена сохранены.",{exact:true}).waitFor();assert.equal(writes,1);assert.equal(reads,width===1440?2:1);assert.equal((await direct(path,undefined)).max_attempts,desired);
   await p.unroute(routeMatch);
   const remote=await direct(path,undefined);const remoteChange={expected_revision:remote.revision,release_at:remote.release_at,deadline_at:remote.deadline_at,max_attempts:desired+1,submission_deadline:null};
   await direct(path,remoteChange);
   await max.fill(String(desired+2));await panel.getByRole("button",{name:"Сохранить правила экзамена"}).click();
   await panel.getByText("Правила изменились или не приняты.",{exact:false}).waitFor();assert.equal(await max.inputValue(),String(desired+1));assert.equal((await direct(path,undefined)).max_attempts,desired+1);
   await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await panel.waitFor({state:"detached"});
  });console.log("REAL_WEB_AUTHOR_POLICY_LOST_ACK_CONFLICT_OK",width);
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
