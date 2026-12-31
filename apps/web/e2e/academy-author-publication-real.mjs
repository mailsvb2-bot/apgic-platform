import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";

const api=process.env.APGIC_ACADEMY_CURRICULUM_ORIGIN,f=JSON.parse(process.env.APGIC_ACADEMY_CURRICULUM_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const signed=(cookie,owner)=>async(path,body,expected=owner)=>{const response=await fetch(api+path,{method:body===undefined?"GET":"POST",headers:{Cookie:cookie,"Content-Type":"application/json","X-Academy-Identity":expected},body:body===undefined?undefined:JSON.stringify(body)});if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.json()};
const web=await startOwnedNext({api,readyPath:"/academy",prefix:"apg-publication-tls-"});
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
  const course=width===390?f.mobile:f.desktop,version=width===390?f.mobileVersion:f.desktopVersion;
  await session(width,f.author,async(p,setCookie)=>{
   await p.goto(tlsBase+"/academy?tab=courses&course_id="+course+"&version_id="+version);
   await p.getByRole("button",{name:"3. Публикация"}).click();
   await p.locator("#academy-original-rights").fill("Synthetic original author material");
   await p.getByRole("checkbox",{name:"Подтверждаю авторство и право публикации"}).check();
   let rightsWrites=0,rightsCommitted=false,dropRightsRead=width===1440;
   await p.route(url=>url.pathname===`/v1/academy/courses/${course}/versions/${version}/rights/original`,async route=>{
    const req=route.request();assert.equal(req.headers()["x-academy-identity"],f.authorID);
    if(req.method()==="POST"){rightsWrites++;const result=await route.fetch();assert.ok(result.ok());rightsCommitted=true;if(width===390)await route.abort();else await route.fulfill({response:result});}
    else if(rightsCommitted&&dropRightsRead){dropRightsRead=false;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}});}
    else await route.continue();
   });
   const rights=p.getByRole("region",{name:"Декларация авторских прав"});
   await rights.getByRole("button",{name:"Подтвердить права"}).click();
   if(width===1440){await rights.getByRole("status").filter({hasText:"UNAVAILABLE"}).waitFor();await rights.getByRole("button",{name:"Подтвердить права"}).click();}
   await rights.getByRole("status").filter({hasText:"Права подтверждены"}).waitFor();
   assert.equal(rightsWrites,1);
   const exactRights=await signed(f.author,f.authorID)(`/v1/academy/courses/${course}/versions/${version}/rights/original`);
   assert.equal(exactRights.confirmed,true);assert.equal(exactRights.provenance_ref,"Synthetic original author material");
   let writes=0,reads=0,dropRead=width===1440,committed=false;
   await p.route(url=>url.pathname===`/v1/academy/courses/${course}/versions/${version}/publish/confirmed-owner`,async route=>{
    const req=route.request();assert.equal(req.headers()["x-academy-identity"],f.authorID);
    if(req.method()==="POST"){writes++;const result=await route.fetch();assert.ok(result.ok());committed=true;await route.abort();}
    else{reads++;if(committed&&dropRead){dropRead=false;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}});}else await route.continue();}
   });
   await p.getByRole("button",{name:"Опубликовать курс"}).click();
   if(width===1440)await p.getByRole("button",{name:"Проверить публикацию без повторной записи"}).click();
   await p.getByRole("status").filter({hasText:"Курс опубликован"}).waitFor();
   assert.equal(writes,1);assert.equal(reads,width===1440?3:2);assert.equal(rightsWrites,1);
   const exact=await signed(f.author,f.authorID)(`/v1/academy/courses/${course}/versions/${version}/publish/confirmed-owner`);
   assert.equal(exact.state,"PUBLISHED");assert.equal(exact.version_id,version);
   await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await p.getByText("Synthetic publication recovery",{exact:true}).first().waitFor({state:"detached"});
  });console.log("REAL_WEB_PUBLICATION_LOST_ACK_OK",width);
 }}finally{await browser.close()}
}finally{await web.close();}
