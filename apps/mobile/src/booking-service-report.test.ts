import test from "node:test";
import assert from "node:assert/strict";
import {bookingReportEligible,readBookingReportJourney,requireBookingServiceReportView} from "../../../packages/contracts/src/booking-service-report.ts";
import {readPersonalSessionJSON} from "./client-personal-session.ts";
const booking="00000000-0000-4000-8000-000000000001",id="00000000-0000-4000-8000-000000000002",time="2026-12-26T12:00:00Z";
const receipt={id,kind:"COMPLAINT",state:"RECEIVED",created_at:time};
test("readback distinguishes allegations, immutable outcomes and missing receipt; no medical or money action",async()=>{
 assert.ok(bookingReportEligible("CANCELLED"));assert.ok(!bookingReportEligible("HELD"));
 const paths:string[]=[];
 const got=await readBookingReportJourney(booking,"COMPLAINT",async(path,init)=>{paths.push(path);return {ok:true,status:200,value:init?.method==="POST"?receipt:{booking_id:booking,reports:[{...receipt,state:"NOT_CONFIRMED",decided_at:time,reason:"private"}]}}});
 assert.equal(got.reports[0].state,"NOT_CONFIRMED");assert.equal("reason" in got.reports[0],false);
 assert.deepEqual(paths,["/v1/booking-service-reports","/v1/client/bookings/"+booking+"/service-reports"]);
 await assert.rejects(readBookingReportJourney(booking,"COMPLAINT",async(_path,init)=>({ok:true,status:200,value:init?.method==="POST"?receipt:{booking_id:booking,reports:[]}})),/BOOKING_REPORT_INVALID/);
 assert.throws(()=>requireBookingServiceReportView({booking_id:id,reports:[receipt]},booking));
 assert.throws(()=>requireBookingServiceReportView({booking_id:booking,reports:[receipt,receipt]},booking));
 assert.throws(()=>requireBookingServiceReportView({booking_id:booking,reports:[{...receipt,state:"CONFIRMED"}]},booking));
});
test("native signed transport is exact and fences delayed account switch",async()=>{
 const session={baseURL:"https://example.test",sessionCookie:"session=synthetic"};
 let current=true;
 const send:typeof fetch=async(url,init)=>{assert.equal(String(url),"https://example.test/v1/booking-service-reports");assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);current=false;return new Response(JSON.stringify(receipt));};
 await assert.rejects(readPersonalSessionJSON(session,"/v1/booking-service-reports",{method:"POST",body:"{}"},()=>current,send),/PERSONAL_SESSION_CHANGED/);
 await assert.rejects(readPersonalSessionJSON(session,"/v1/booking-service-reports",{method:"GET"},()=>true,send),/PERSONAL_REQUEST_INVALID/);
});
