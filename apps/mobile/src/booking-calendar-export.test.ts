import assert from "node:assert/strict";
import test from "node:test";
import {bookingCalendarDownloadPath,bookingCalendarPagePath} from "../../../packages/contracts/src/booking-calendar-export.ts";

test("calendar browser handoff sends only a canonical booking reference and no credentials",()=>{
 const id="123E4567-E89B-42D3-A456-426614174001";
 assert.equal(bookingCalendarPagePath(id),"/bookings/"+id.toLowerCase()+"/calendar");
 assert.equal(bookingCalendarDownloadPath(id),"/v1/bookings/"+id.toLowerCase()+"/calendar.ics");
 for(const bad of ["https://example.com/",id+"?token=bad",id+"/../admin",id+"#token",""]){
  assert.throws(()=>bookingCalendarPagePath(bad));assert.throws(()=>bookingCalendarDownloadPath(bad));
 }
});

test("live event snapshot path is exact and renderer payload cannot include private or external instructions",async()=>{
 const {liveEventCalendarDownloadPath,liveEventCalendarPagePath,liveCalendarAvailable,privateCalendarSnapshotValid}=await import("../../../packages/contracts/src/booking-calendar-export.ts");
 const id="123e4567-e89b-42d3-a456-426614174001";assert.equal(liveEventCalendarPagePath(id),"/live-events/"+id+"/calendar");assert.equal(liveEventCalendarDownloadPath(id),"/v1/live-events/"+id+"/calendar.ics");assert.throws(()=>liveEventCalendarPagePath(id+"?token=bad"));
 assert.equal(liveCalendarAvailable("PUBLISHED","REGISTERED",true),true);assert.equal(liveCalendarAvailable("PUBLISHED","REGISTERED",false),false);assert.equal(liveCalendarAvailable("CANCELLED","REGISTERED",true),false);assert.equal(liveCalendarAvailable("LIVE","REGISTERED",true,"2000-01-01T00:00:00Z"),false);
 const body=["BEGIN:VCALENDAR","VERSION:2.0","PRODID:-//APGIC//Live Event Export//RU","CALSCALE:GREGORIAN","BEGIN:VEVENT","UID:0123456789abcdef0123456789abcdef@apgic.ru","SEQUENCE:0","DTSTAMP:20270101T080000Z","LAST-MODIFIED:20270101T080000Z","DTSTART:20270101T090000Z","DTEND:20270101T100000Z","SUMMARY:Встреча","CLASS:PRIVATE","STATUS:CONFIRMED","END:VEVENT","END:VCALENDAR",""] .join("\r\n");
 assert.equal(privateCalendarSnapshotValid(body,"live-event"),true);assert.equal(privateCalendarSnapshotValid(body,"booking"),false);assert.equal(privateCalendarSnapshotValid(body.replace("SUMMARY:Встреча","SUMMARY:Встреча\r\nURL:https://foreign.invalid"),"live-event"),false);
});

test("native calendar requires signed same owner, exact registration and private snapshot before browser handoff",async()=>{
 const {openNativeLiveCalendar}=await import("./native-live-calendar.ts");
 const event="123e4567-e89b-42d3-a456-426614174001",identity="123e4567-e89b-42d3-a456-426614174002",regID="123e4567-e89b-42d3-a456-426614174003",time="2027-01-01T08:00:00Z";
 const personal={identity_id:identity,as_of:time,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
 const reg={id:regID,event_id:event,identity_id:identity,state:"REGISTERED",registered_at:time,event_state:"PUBLISHED",payment_verified:true};
 const body=["BEGIN:VCALENDAR","VERSION:2.0","PRODID:-//APGIC//Live Event Export//RU","CALSCALE:GREGORIAN","BEGIN:VEVENT","UID:0123456789abcdef0123456789abcdef@apgic.ru","SEQUENCE:0","DTSTAMP:20270101T080000Z","LAST-MODIFIED:20270101T080000Z","DTSTART:20270101T090000Z","DTEND:20270101T100000Z","SUMMARY:Встреча","CLASS:PRIVATE","STATUS:CONFIRMED","END:VEVENT","END:VCALENDAR",""] .join("\r\n");
 for(const mode of ["success","unpaid","wrong-owner","revoked","switch","forged-file","foreign-redirect"]){
  let current=true,reads=0,opens=0,calendar=0;
  const result=openNativeLiveCalendar({baseURL:"https://api.invalid",sessionCookie:"synthetic=owner"},event,identity,true,regID,()=>current,async uri=>{assert.equal(uri,"https://apgic.ru/live-events/"+event+"/calendar");opens++},async(url,init)=>{
   assert.equal(new Headers(init?.headers).get("Cookie"),"synthetic=owner");const path=new URL(String(url)).pathname;
   if(path==="/v1/client/personal")return Response.json(mode==="wrong-owner"?{...personal,identity_id:regID}:personal);
   assert.equal(new Headers(init?.headers).get("X-Live-Identity"),identity);
   if(path.endsWith("/registration")){reads++;return Response.json({...reg,...(mode==="unpaid"?{payment_verified:false}:mode==="revoked"&&reads===2?{state:"CANCELLED"}:{})});}
   assert.equal(path,"/v1/live-events/"+event+"/calendar.ics");assert.equal(init?.redirect,"error");calendar++;
   if(mode==="switch")current=false;
   return new Response(mode==="forged-file"?body.replace("SUMMARY:Встреча","SUMMARY:Встреча\r\nURL:https://foreign.invalid"):body,{status:mode==="foreign-redirect"?302:200,headers:{"Content-Type":"text/calendar"}});
  });
  if(mode==="success"){assert.equal(await result,true);assert.equal(opens,1);assert.equal(calendar,1);assert.equal(reads,2);}
  else{await assert.rejects(result);assert.equal(opens,0);assert.equal(calendar,["unpaid","wrong-owner"].includes(mode)?0:1);}
 }
});

test("native booking opens browser only for exact signed owner, exact confirmed calendar and unchanged appointment",async()=>{
 const {openNativeBookingCalendar}=await import("./native-booking-calendar.ts");
 const id="123e4567-e89b-42d3-a456-426614174001",identity="123e4567-e89b-42d3-a456-426614174002",other="123e4567-e89b-42d3-a456-426614174003";
 const start="2099-01-01T09:00:00Z",end="2099-01-01T10:00:00Z";
 const booking={booking_id:id,state:"CONFIRMED" as const,starts_at:start,ends_at:end};
 const personal={identity_id:identity,as_of:"2098-12-01T08:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
 const body=["BEGIN:VCALENDAR","VERSION:2.0","PRODID:-//APGIC//Booking Export//RU","CALSCALE:GREGORIAN","BEGIN:VEVENT","UID:0123456789abcdef0123456789abcdef@apgic.ru","SEQUENCE:0","DTSTAMP:20981201T080000Z","LAST-MODIFIED:20981201T080000Z","DTSTART:20990101T090000Z","DTEND:20990101T100000Z","SUMMARY:Встреча","CLASS:PRIVATE","STATUS:CONFIRMED","END:VEVENT","END:VCALENDAR",""].join("\r\n");
 for(const mode of ["success","owner-before","owner-after","changed-booking","wrong-file-time","invalid-file","missing-file","context-changed","readback-timeout"]){
  const paths:string[]=[];let opens=0,live=true,ownerReads=0;
  const result=openNativeBookingCalendar({baseURL:"https://apgic.ru",sessionCookie:"owner=fixture"},booking,identity,()=>live,async url=>{
   assert.equal(url,"https://apgic.ru/bookings/"+id+"/calendar");opens++;
  },async(url,init)=>{
   const path=new URL(String(url)).pathname;paths.push(path);
   assert.equal(new Headers(init?.headers).get("Cookie"),"owner=fixture");
   assert.equal(init?.cache,"no-store");
   if(path==="/v1/client/personal"){
    ownerReads++;assert.equal(new Headers(init?.headers).get("X-Client-Personal-Identity"),identity);
    return Response.json({...personal,identity_id:mode==="owner-before"||mode==="owner-after"&&ownerReads===2?other:identity});
   }
   if(path.endsWith("/calendar.ics")){
    assert.equal(new Headers(init?.headers).get("X-Client-Personal-Identity"),identity);assert.equal(init?.redirect,"error");
    if(mode==="context-changed")live=false;
    const value=mode==="invalid-file"?body.replace("SUMMARY:Встреча","SUMMARY:Недопустимый текст"):mode==="wrong-file-time"?body.replace("DTSTART:20990101T090000Z","DTSTART:20990101T093000Z"):body;
    return new Response(value,{status:mode==="missing-file"?503:200,headers:{"Content-Type":"text/calendar"}});
   }
   assert.equal(path,"/v1/bookings/"+id+"/reschedule-requests");
   if(mode==="readback-timeout")return await new Promise<Response>(()=>{});
   return Response.json({booking:{...booking,...(mode==="changed-booking"?{starts_at:"2099-01-01T09:30:00Z"}:{})},requests:[]});
  },mode==="readback-timeout"?20:8000);
  if(mode==="success"){
   assert.equal(await result,true);assert.equal(opens,1);assert.deepEqual(paths,["/v1/client/personal","/v1/bookings/"+id+"/calendar.ics","/v1/bookings/"+id+"/reschedule-requests","/v1/client/personal"]);
  }else{await assert.rejects(result);assert.equal(opens,0);}
 }
});
