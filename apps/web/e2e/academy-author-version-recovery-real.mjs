import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
const api=process.env.APGIC_ACADEMY_VERSION_ORIGIN,f=JSON.parse(process.env.APGIC_ACADEMY_VERSION_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const web=await startOwnedNext({api,readyPath:"/academy",prefix:"apg-author-version-tls-"}),{tlsBase}=web;
const signed=async(path,cookie,owner)=>{const r=await fetch(api+path,{headers:{Cookie:cookie,...(owner?{"X-Academy-Identity":owner}:{})},signal:AbortSignal.timeout(10000)});assert.equal(r.status,200);return r.json()};
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const c=width===390?f.mobile:f.desktop,context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const split=f.owner.indexOf("=");await context.addCookies([{name:f.owner.slice(0,split),value:f.owner.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();await page.goto(tlsBase+"/academy?tab=courses");
   const row=page.locator("article").filter({has:page.getByRole("heading",{name:c.title,exact:true})});
   await row.getByText("Версия 1 · PUBLISHED",{exact:true}).waitFor();
   let posts=0,reads=0,committed=false,withdrawRead=width===1440,receipt=null;
   const versionPath=`/v1/academy/courses/${c.course}/versions`;
   const exactPath="/v1/academy/my-courses?selected="+c.course;
   await page.route(url=>url.pathname===versionPath,async route=>{
    assert.equal(route.request().method(),"POST");posts++;
    assert.equal(route.request().headers()["x-academy-identity"],f.ownerID);assert.equal(route.request().headers()["x-academy-source-version"],c.version);
    const response=await route.fetch();assert.equal(response.status(),201);receipt=await response.json();assert.equal(receipt.id,c.course);assert.equal(receipt.version_no,2);assert.equal(receipt.state,"DRAFT");
    committed=true;await route.abort("failed");
   });
   await page.route(url=>url.pathname==="/v1/academy/my-courses"&&url.searchParams.get("selected")===c.course,async route=>{
    reads++;assert.equal(route.request().headers()["x-academy-identity"],f.ownerID);
    if(committed&&withdrawRead){withdrawRead=false;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}});return;}await route.continue();
   });
   await row.getByRole("button",{name:"Новая версия",exact:true}).click();
   // This read is independent of the browser and proves the real command committed.
   for(let i=0;i<100&&!committed;i++)await new Promise(r=>setTimeout(r,50));
   assert.ok(committed);assert.equal(posts,1);
   const exact=(await signed(exactPath,f.owner,f.ownerID)).courses[0];
   assert.equal(exact.version_id,receipt.version_id);assert.equal(exact.state,"DRAFT");
   console.log("REAL_WEB_ACADEMY_VERSION_COMMITTED",width);
   if(width===1440){
    const recovery=row.getByRole("button",{name:"Проверить новую версию",exact:true});
    await recovery.waitFor({timeout:5000});
    assert.equal(await row.getByRole("button",{name:"Новая версия",exact:true}).isEnabled(),false);
    await recovery.click();
   }
   await page.getByText("Версия 2 · Черновик",{exact:true}).waitFor({timeout:5000});
   await page.getByRole("heading",{name:c.title,exact:true}).waitFor();
   assert.equal(posts,1);assert.equal(reads,width===1440?3:2);
   await page.getByRole("button",{name:"← Все курсы"}).click();
   await row.getByText("Версия 2 · DRAFT",{exact:true}).waitFor();
   assert.equal(await row.getByRole("button",{name:"Новая версия",exact:true}).isEnabled(),false);
   const publicCourse=(await signed("/v1/academy/courses?selected="+c.course,f.buyer)).courses[0];
   assert.equal(publicCourse.version_id,c.version);
   console.log("REAL_WEB_ACADEMY_VERSION_RECOVERY_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{await web.close()}
