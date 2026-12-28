import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {academyCertificatePagePath,requireAcademyCertificatePage,academyReadVerificationPath} from "../../../packages/contracts/src/academy-completion.ts";
const api=process.env.APGIC_CERTIFICATE_HISTORY_ORIGIN,f=JSON.parse(process.env.APGIC_CERTIFICATE_HISTORY_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const read=(cookie,owner)=>async(path,headers={})=>{const response=await fetch(api+path,{headers:{Cookie:cookie,"X-Academy-Identity":owner,...headers}});if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.json()};
const own=read(f.learner,f.learnerID),other=read(f.foreign,f.foreignID);
let after="",oldest,seen=new Set();
for(let i=0;i<6;i++){
 const page=requireAcademyCertificatePage(await own(academyCertificatePagePath(after)),f.learnerID,after);
 for(const row of page.certificates){assert.ok(!seen.has(row.id));seen.add(row.id);if(row.id===f.oldest)oldest=row;}
 after=page.next_cursor??"";
}
assert.equal(seen.size,101);assert.equal(after,"");assert.ok(oldest);assert.equal(oldest.learning_access_state,"REVOKED");
const verified=await academyReadVerificationPath(oldest,f.learnerID,()=>true,own);
assert.equal(verified.certificate.id,f.oldest);
await assert.rejects(academyReadVerificationPath(oldest,f.learnerID,()=>true,other));
console.log("REAL_SIGNED_NATIVE_CERTIFICATE_HISTORY_OK",seen.size);
const port=43402,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43403";
const temp=mkdtempSync(join(tmpdir(),"apg-certificate-history-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43403,"127.0.0.1",r));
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
  await session(width,f.learner,async(p,setCookie)=>{
   await p.goto(tlsBase+"/academy?tab=learning");
   const history=p.getByRole("region",{name:"Мои сертификаты"});
   await history.waitFor();
   for(let i=0;i<5;i++)await history.getByRole("button",{name:"Более ранние сертификаты"}).click();
   const row=history.getByText(f.title+" · версия",{exact:false});await row.waitFor();
   assert.match(await row.textContent(),/доступ к урокам отозван/);
   assert.equal(await history.locator("a[href*='/academy/certificates/']").count(),0);
   const button=row.getByRole("button",{name:"Проверить сертификат"});
   if(width===390){
    const readback=p.waitForResponse(r=>new URL(r.url()).pathname==="/v1/academy/enrollments/"+f.enrollment+"/certificate"&&r.status()===200);
    await button.click();await readback;
    await p.waitForURL(tlsBase+verified.path);
    await p.getByRole("heading",{name:"Проверка сертификата обучения"}).waitFor();
   }else{
    await setCookie(f.foreign);
    await button.click();
    await row.waitFor({state:"detached"});
    assert.equal(new URL(p.url()).pathname,"/academy");
   }
  });console.log("REAL_WEB_ACADEMY_CERTIFICATE_HISTORY_OK",width);
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
