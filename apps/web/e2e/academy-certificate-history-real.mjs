import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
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
const web=await startOwnedNext({api,readyPath:"/academy",prefix:"apg-certificate-history-tls-"});
const {tlsBase}=web;
try{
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
}finally{await web.close();}
