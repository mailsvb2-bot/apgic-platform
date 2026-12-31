import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readAcademyCatalogPage} from "../../../packages/contracts/src/academy-public-catalog.ts";
const api=process.env.APGIC_ACADEMY_CATALOG_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_ACADEMY_CATALOG_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const nativeRead=async path=>{const r=await fetch(api+path,{headers:{Cookie:fixture.cookie},cache:"no-store"});assert.ok(r.ok);return r.json()};
const first=await readAcademyCatalogPage(nativeRead);assert.equal(first.courses.length,100);assert.equal(first.next_cursor,fixture.cursor);
const second=await readAcademyCatalogPage(nativeRead,{after:first.next_cursor});assert.equal(second.courses.length,1);assert.equal(second.courses[0].id,fixture.course);
const exact=await readAcademyCatalogPage(nativeRead,{selected:fixture.course});assert.equal(exact.courses[0].id,fixture.course);
console.log("REAL_NATIVE_ACADEMY_PUBLIC_CATALOG_READ_OK");
const searched=await readAcademyCatalogPage(nativeRead,{query:"психотерапия"});assert.equal(searched.search_query,"психотерапия");assert.equal(searched.courses.length,1);assert.equal(searched.courses[0].id,fixture.course);
const term="PUBLIC CATALOG SYNTHETIC";
const searchFirst=await readAcademyCatalogPage(nativeRead,{query:term});assert.equal(searchFirst.courses.length,100);assert.ok(searchFirst.next_cursor);assert.notEqual(searchFirst.next_cursor,fixture.cursor);
const searchTail=await readAcademyCatalogPage(nativeRead,{query:term,after:searchFirst.next_cursor});assert.equal(searchTail.courses[0].id,fixture.course);assert.equal(searchTail.search_query,term);
console.log("REAL_NATIVE_ACADEMY_PUBLIC_CATALOG_SEARCH_OK");
const port=43394,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43395";
const temp=mkdtempSync(join(tmpdir(),"apg-catalog-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43395,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/academy")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const split=fixture.cookie.indexOf("=");await context.addCookies([{name:fixture.cookie.slice(0,split),value:fixture.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();await page.goto(tlsBase+"/academy?tab=catalog");
   const next=page.getByRole("button",{name:"Следующие курсы каталога"});await next.waitFor();
   assert.equal(await page.locator("#course-"+fixture.course).count(),0);
   await next.click();const card=page.locator("#course-"+fixture.course);
   await card.getByRole("heading",{name:fixture.title,exact:true}).waitFor();
   await page.getByRole("button",{name:"Предыдущие страницы каталога"}).click();await next.waitFor();
   assert.equal(await card.count(),0);
   await page.goto(tlsBase+"/academy?tab=catalog#course-"+fixture.course);
   await card.getByRole("heading",{name:fixture.title,exact:true}).waitFor();
   await page.getByRole("button",{name:"Весь каталог"}).click();
   const search=page.getByRole("searchbox",{name:"Поиск по названию или описанию курса"});
   await search.fill(term);await page.getByRole("button",{name:"Найти курсы"}).click();
   await page.getByText("Результаты поиска: "+term,{exact:true}).waitFor();
   await next.waitFor();await next.click();await card.getByRole("heading",{name:fixture.title,exact:true}).waitFor();
   assert.equal(await search.inputValue(),term);
   await page.getByRole("button",{name:"Предыдущие страницы каталога"}).click();await next.waitFor();
   assert.equal(await card.count(),0);
   await search.fill("психотерапия");await page.getByRole("button",{name:"Найти курсы"}).click();
   await card.getByRole("heading",{name:fixture.title,exact:true}).waitFor();assert.equal(await next.count(),0);
   await card.getByRole("button",{name:"Начать бесплатно"}).click();
   await page.getByText("Catalog continuation lesson",{exact:true}).waitFor();
   console.log("REAL_WEB_ACADEMY_CATALOG_SEARCH_ENROLL_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
 const enrollments=await nativeRead("/v1/academy/my-enrollments");
 assert.equal(enrollments.enrollments.filter(e=>e.course_id===fixture.course).length,1);
 console.log("REAL_SIGNED_ACADEMY_LAST_COURSE_SINGLE_ENROLLMENT_OK");
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
