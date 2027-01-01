import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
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
const web=await startOwnedNext({api,readyPath:"/academy",prefix:"apg-catalog-tls-"});
const {tlsBase}=web;
try{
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
}finally{await web.close();}
