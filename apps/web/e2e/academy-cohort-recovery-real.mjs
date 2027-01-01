import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {readAcademyCohortPage} from "../../../packages/contracts/src/academy-cohort-readback.ts";
const api=process.env.APGIC_ACADEMY_COHORT_ORIGIN,f=JSON.parse(process.env.APGIC_ACADEMY_COHORT_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const signed=(cookie,owner)=>async(path,body,expected=owner)=>{const response=await fetch(api+path,{method:body===undefined?"GET":"POST",headers:{Cookie:cookie,"Content-Type":"application/json","X-Academy-Identity":expected},body:body===undefined?undefined:JSON.stringify(body)});if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.json()};
const scope={owner:f.learnerID,enrollment:f.enrollment,version:f.version};
const readExact=()=>readAcademyCohortPage(signed(f.learner,f.learnerID),scope,"",f.cohort);
const first=await readAcademyCohortPage(signed(f.learner,f.learnerID),scope);assert.equal(first.cohorts.length,20);
const second=await readAcademyCohortPage(signed(f.learner,f.learnerID),scope,first.next_cursor);assert.equal(second.cohorts.length,2);assert.equal(second.cohorts.at(-1).id,f.cohort);assert.equal((await readExact()).cohorts[0].is_member,undefined);
console.log("REAL_SIGNED_NATIVE_ACADEMY_COHORT_PAGE_OK");
const web=await startOwnedNext({api,readyPath:"/academy",prefix:"apg-cohort-tls-"});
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
   await p.goto(tlsBase+"/academy?tab=learning");const row=p.getByText(f.courseTitle+" · версия",{exact:false});await row.waitFor();await row.locator("..").getByRole("button",{name:"Продолжить",exact:true}).click();
   await p.getByRole("button",{name:"Следующие потоки"}).click();
   const group=p.getByText(f.label,{exact:true}).locator("..");await group.waitFor();
   if(width===390){let posts=0;await p.route("**/v1/academy/cohorts/"+f.cohort+"/join",async route=>{posts++;await route.fetch();await route.abort()});
    await group.getByRole("button",{name:"Записаться в поток",exact:true}).click();
    await group.getByRole("button",{name:"Вы уже записаны",exact:true}).waitFor();assert.equal(posts,1);
   }else{await group.getByRole("button",{name:"Вы уже записаны",exact:true}).waitFor();}
   assert.equal((await readExact()).cohorts[0].is_member,true);
   await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await group.waitFor({state:"detached"});
  });console.log("REAL_WEB_ACADEMY_COHORT_LOST_ACK_RESTART_OK",width);
 }}finally{await browser.close()}
}finally{await web.close();}
