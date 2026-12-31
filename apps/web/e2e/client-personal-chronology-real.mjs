import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {readPersonalSessionJSON} from "../../mobile/src/client-personal-session.ts";
import {parseClientPersonalView,personalDateTime} from "../../../packages/contracts/src/client-personal.ts";

const api=process.env.APGIC_PERSONAL_CHRONOLOGY_ORIGIN,f=JSON.parse(process.env.APGIC_PERSONAL_CHRONOLOGY_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const session={baseURL:api,sessionCookie:f.ownerCookie};
const read=async()=>parseClientPersonalView((await readPersonalSessionJSON(session,"/v1/client/personal",{},()=>true)).value);
const initial=await read();assert.equal(initial.identity_id,f.ownerID);assert.equal(initial.preferences.time_zone,"Europe/Amsterdam");assert.equal(initial.history.length,2);
assert.equal(initial.upcoming.length,1);
for(const [i,row] of f.intervals.entries()){
 const entry=(i===2?initial.upcoming:initial.history).find(x=>x.booking_id===row.id);
 assert.ok(entry);assert.equal(Date.parse(entry.starts_at),Date.parse(row.start));assert.equal(Date.parse(entry.ends_at),Date.parse(row.end));
}
const first=personalDateTime(f.intervals[0].start,initial.preferences.time_zone),second=personalDateTime(f.intervals[1].start,initial.preferences.time_zone);
assert.match(first,/02:30.*GMT\+02:00/);assert.match(second,/02:30.*GMT\+01:00/);assert.notEqual(first,second);
console.log("REAL_SIGNED_NATIVE_CHRONOLOGY_CONTRACT_OK");
const web=await startOwnedNext({api,readyPath:"/personal",prefix:"apg-personal-chronology-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const c=await browser.newContext({viewport:{width,height:844},timezoneId:width===390?"America/New_York":"UTC",ignoreHTTPSErrors:true});
  try{
   const split=f.ownerCookie.indexOf("=");await c.addCookies([{name:f.ownerCookie.slice(0,split),value:f.ownerCookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const p=await c.newPage();const writes=[];
   p.on("request",r=>{if(new URL(r.url()).pathname.startsWith("/v1/")&&r.method()!=="GET")writes.push([r.method(),new URL(r.url()).pathname]);});
   await p.goto(tlsBase+"/personal");
   const history=p.getByRole("region",{name:"История встреч"}),upcoming=p.getByRole("region",{name:"Предстоящие записи"});
   for(const [i,row] of f.intervals.entries()){
    const region=i===2?upcoming:history;
    for(const field of ["start","end"]){
     const time=region.locator("time").filter({hasText:personalDateTime(row[field],"Europe/Amsterdam")});await time.waitFor();assert.equal(await time.count(),1);
    }
   }
   assert.equal(await history.locator("li.personal-booking").count(),2);
   if(width===1440){
    await p.getByLabel("Часовой пояс").selectOption("Europe/Moscow");
    await p.getByRole("button",{name:"Сохранить настройки"}).click();
    await history.locator("time").filter({hasText:personalDateTime(f.intervals[1].start,"Europe/Moscow")}).waitFor();
    assert.equal((await read()).preferences.time_zone,"Europe/Moscow");
    assert.deepEqual(writes,[["PUT","/v1/client/personal/preferences/confirmed-owner"]]);
   }else assert.deepEqual(writes,[]);
   console.log("REAL_WEB_PERSONAL_CHRONOLOGY_OK",width);
  }finally{await c.close();}
 }}finally{await browser.close();}
}finally{await web.close();}
