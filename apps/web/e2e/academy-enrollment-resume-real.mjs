import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
const api=process.env.APGIC_ACADEMY_RESUME_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_ACADEMY_RESUME_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
import {confirmAcademyLesson} from "../../../packages/contracts/src/academy-lesson-completion.ts";
import {readNativeAcademyEnrollmentPage} from "../../mobile/src/mobile-academy-resume.ts";
const signedRead=(cookie)=>async(path,headers,signal)=>{const response=await fetch(api+path,{headers:{Cookie:cookie,...headers},signal,cache:"no-store"});if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.json()};
const native=readNativeAcademyEnrollmentPage;
const first=await native(signedRead(fixture.owner),"","",fixture.buyer);assert.equal(first.enrollments.length,100);assert.ok(first.next_cursor);assert.ok(!first.enrollments.some(e=>e.id===fixture.enrollment));
const second=await native(signedRead(fixture.owner),first.next_cursor,"",fixture.buyer);assert.equal(second.enrollments.length,2);assert.equal(second.enrollments.at(-1).id,fixture.enrollment);
const exact=await native(signedRead(fixture.owner),"",fixture.enrollment,fixture.buyer);assert.equal(exact.progress.action,"CONTINUE_LESSON");assert.equal(exact.progress.next_lesson_id,fixture.lesson);
await assert.rejects(native(signedRead(fixture.foreign),first.next_cursor,"",fixture.foreignID),e=>e.status===404);await assert.rejects(native(signedRead(fixture.foreign),"",fixture.enrollment,fixture.buyer),e=>e.status===403);
console.log("REAL_NATIVE_ACADEMY_RESUME_OLD_PAGE_OK");
const nativeInitial=await native(signedRead(fixture.owner),"",fixture.nativeEnrollment,fixture.buyer);
const nativeReadProgress=async()=>{
 const p=await native(signedRead(fixture.owner),"",fixture.nativeEnrollment,fixture.buyer);
 const data=await signedRead(fixture.owner)("/v1/academy/enrollments/"+fixture.nativeEnrollment+"/learn");
 const final=await native(signedRead(fixture.owner),"",fixture.nativeEnrollment,fixture.buyer);
 assert.equal(p.enrollments[0].version_id,final.enrollments[0].version_id);
 return {owner:final.identity_id,enrolled:final.enrollments[0],progress:final.progress,lessons:data.lessons};
};
let nativeWrites=0;
const nativeRecorded=await confirmAcademyLesson(fixture.buyer,nativeInitial.enrollments[0],{id:fixture.nativeLesson,kind:"READING"},()=>true,nativeReadProgress,async(path,owner)=>{
 nativeWrites++;const r=await fetch(api+path,{method:"POST",headers:{Cookie:fixture.owner,"X-Academy-Identity":owner,"Content-Type":"application/json"},body:"{}"});assert.equal(r.status,200);throw Error("synthetic response lost after actual commit");
});
assert.equal(nativeWrites,1);assert.equal(nativeRecorded.confirmed,true);assert.equal(nativeRecorded.acknowledged,false);
console.log("REAL_NATIVE_LESSON_PROGRESS_LOST_ACK_OK");

const web=await startOwnedNext({api,readyPath:"/academy",prefix:"apg-academy-resume-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(fixture.owner);const page=await context.newPage();await page.goto(tlsBase+"/academy?tab=learning");
   await page.getByRole("button",{name:"Более ранние обучения"}).waitFor();assert.equal(await page.getByText(fixture.courseTitle+" · версия",{exact:false}).count(),0);
   await page.getByRole("button",{name:"Более ранние обучения"}).click();const old=page.getByText(fixture.courseTitle+" · версия",{exact:false});await old.waitFor();await old.locator("..").getByRole("button",{name:"Продолжить",exact:true}).click();
   await page.getByRole("heading",{name:"Прохождение курса"}).waitFor();await page.getByText("Synthetic test lesson",{exact:true}).waitFor();
   if(width===390){
    let writes=0;await page.route("**/v1/academy/enrollments/"+fixture.enrollment+"/lessons/"+fixture.lesson+"/complete/confirmed-owner",async route=>{
     writes++;assert.equal(route.request().headers()["x-academy-identity"],fixture.buyer);const r=await route.fetch();assert.equal(r.status(),200);await route.abort("connectionreset");
    });
    await page.getByText("Выполнено уроков: 0 из 1.",{exact:true}).waitFor();await page.getByRole("link",{name:"Перейти к уроку"}).click();await page.locator("#academy-lesson-"+fixture.lesson).getByRole("button",{name:"Отметить выполнение"}).click();
    await page.getByText("Чтение подтверждено.",{exact:true}).waitFor();assert.equal(writes,1);
    console.log("REAL_WEB_LESSON_PROGRESS_LOST_ACK_OK");
   }
   await page.getByText("Выполнено уроков: 1 из 1.",{exact:true}).waitFor();await page.getByText("Все уроки выполнены. Можно завершить курс.",{exact:true}).waitFor();
   // The open old enrollment remains current even after paginating to first page.
   await page.getByRole("button",{name:"Более новые обучения"}).click();await page.getByText("Synthetic test lesson",{exact:true}).waitFor();await page.getByRole("button",{name:"Более ранние обучения"}).waitFor();
   await setCookie(fixture.foreign);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await page.getByText("Synthetic test lesson",{exact:true}).waitFor({state:"detached"});assert.equal(await page.getByText(fixture.courseTitle+" · версия",{exact:false}).count(),0);
   console.log("REAL_WEB_ACADEMY_OLD_ENROLLMENT_RESUME_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
 const done=await native(signedRead(fixture.owner),"",fixture.enrollment,fixture.buyer);assert.equal(done.progress.action,"COMPLETE_COURSE");assert.equal(done.progress.completed,1);console.log("REAL_NATIVE_ACADEMY_RESUME_PROGRESS_OK");
}finally{await web.close();}
