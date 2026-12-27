import test from "node:test";
import assert from "node:assert/strict";
import {bookingReportEligible,readBookingReportJourney,requireBookingServiceReportView} from "../../../packages/contracts/src/booking-service-report.ts";
import {readPersonalSessionJSON} from "./client-personal-session.ts";
const booking="00000000-0000-4000-8000-000000000001",id="00000000-0000-4000-8000-000000000002",time="2026-12-26T12:00:00Z";
const receipt={id,kind:"COMPLAINT",state:"RECEIVED",created_at:time};
const actor="11111111-1111-4111-8111-111111111111";
const personal={identity_id:actor,as_of:time,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
const initial={reporter_role:"CLIENT",identity_id:actor,booking_id:booking,technical_failure_eligible:true,reports:[]};
const ok=(value:unknown)=>({ok:true,status:200,value});
test("technical support lost acknowledgement resolves to canonical signed receipt exactly once",async()=>{
 let writes=0,stored=false;
 const technical={...receipt,kind:"TECHNICAL_FAILURE"};
 const got=await readBookingReportJourney(booking,"TECHNICAL_FAILURE",async(path,init)=>{
  if(path==="/v1/client/personal")return ok(personal);
  assert.equal(new Headers(init?.headers).get("X-Booking-Report-Identity"),actor);
  if(init?.method==="POST"){writes++;stored=true;throw Error("NETWORK");}
  return ok({...initial,reports:stored?[{...technical,state:"NOT_CONFIRMED",decided_at:time,reason:"private"}]:[]});
 },actor);
 assert.equal(got.reports[0].state,"NOT_CONFIRMED");assert.equal("reason" in got.reports[0],false);assert.equal(writes,1);
});
test("technical support rejects missing canonical eligibility, owner switch, absent receipt and malformed data",async()=>{
 assert.ok(bookingReportEligible("CANCELLED"));assert.ok(!bookingReportEligible("HELD"));
 let writes=0;
 const request=async(path:string,init?:RequestInit)=>{if(path==="/v1/client/personal")return ok(personal);if(init?.method==="POST")writes++;return ok({...initial,technical_failure_eligible:false});};
 await assert.rejects(readBookingReportJourney(booking,"TECHNICAL_FAILURE",request),/BOOKING_REPORT_DENIED/);assert.equal(writes,0);
 await assert.rejects(readBookingReportJourney(booking,"COMPLAINT",request,id),/BOOKING_REPORT_DENIED/);assert.equal(writes,0);
 await assert.rejects(readBookingReportJourney(booking,"COMPLAINT",request,actor),/BOOKING_REPORT_INVALID/);assert.equal(writes,1);
 assert.throws(()=>requireBookingServiceReportView({...initial,booking_id:id,reports:[receipt]},booking));
 assert.throws(()=>requireBookingServiceReportView({...initial,reports:[receipt,receipt]},booking));
 assert.throws(()=>requireBookingServiceReportView({...initial,reports:[{...receipt,state:"CONFIRMED"}]},booking));
});
test("native signed transport is exact and fences delayed account switch",async()=>{
 const session={baseURL:"https://example.test",sessionCookie:"session=synthetic"};
 let current=true;
 const send:typeof fetch=async(url,init)=>{assert.equal(String(url),"https://example.test/v1/booking-service-reports");assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);current=false;return new Response(JSON.stringify(receipt));};
 await assert.rejects(readPersonalSessionJSON(session,"/v1/booking-service-reports",{method:"POST",body:"{}"},()=>current,send),/PERSONAL_SESSION_CHANGED/);
 await assert.rejects(readPersonalSessionJSON(session,"/v1/booking-service-reports",{method:"GET"},()=>true,send),/PERSONAL_REQUEST_INVALID/);
});
test("specialist reports only its own technical role and one POST",async()=>{
 const technical={...receipt,kind:"TECHNICAL_FAILURE"};
 const own={...initial,reporter_role:"SPECIALIST"};
 let writes=0,stored=false;
 const request=async(path:string,init?:RequestInit)=>{
  if(path==="/v1/client/personal")return ok(personal);
  if(init?.method==="POST"){assert.equal(path,"/v1/specialist/booking-technical-reports");writes++;stored=true;throw Error("NETWORK");}
  assert.equal(path,"/v1/specialist/bookings/"+booking+"/technical-reports");
  return ok({...own,reports:stored?[technical]:[]});
 };
 await assert.rejects(readBookingReportJourney(booking,"COMPLAINT",request,actor,"SPECIALIST"),/BOOKING_REPORT_DENIED/);
 const got=await readBookingReportJourney(booking,"TECHNICAL_FAILURE",request,actor,"SPECIALIST");assert.equal(got.reports[0].id,id);assert.equal(writes,1);
 assert.throws(()=>requireBookingServiceReportView({...own,reports:[receipt]},booking,actor,"SPECIALIST"));
 assert.throws(()=>requireBookingServiceReportView(initial,booking,actor,"SPECIALIST"));
});
