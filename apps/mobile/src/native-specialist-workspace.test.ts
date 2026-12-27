import assert from "node:assert/strict";
import test from "node:test";
import {parseSpecialistWorkspace,specialistMonthRange,specialistWorkspaceGroups,specialistConsultationMayInspect,specialistConsultationMayEnter} from "../../../packages/contracts/src/specialist-workspace.ts";
import {readNativeSpecialistWorkspace,inspectNativeSpecialistConsultation} from "./native-specialist-workspace.ts";
const actor="11111111-1111-4111-8111-111111111111",foreign="22222222-2222-4222-8222-222222222222",booking="33333333-3333-4333-8333-333333333333";
const month="2029-01",range=specialistMonthRange(month),start="2029-01-15T12:00:00Z",end="2029-01-15T13:00:00Z";
const row={slot_id:"44444444-4444-4444-8444-444444444444",booking_id:booking,booking_state:"CONFIRMED",starts_at:start,ends_at:end};
const session={baseURL:"https://apgic.ru",sessionCookie:"__Host-apgic_session=synthetic"};
const view={identity_id:actor,...range,entries:[row]};
const workspace=(identity:string)=>({workspaces:[{workspace_id:"specialist:44444444-4444-4444-8444-444444444444",identity_id:identity,tenant_id:identity,kind:"SPECIALIST",authorization_decision:"ALLOW",reason_code:"WORKSPACE_ALLOWED"}]});
test("canonical specialist grouping keeps cancelled/technical history distinct, never creates a room grant",()=>{
 const confirmed={...row,booking_id:"55555555-5555-4555-8555-555555555555"},cancelled={...row,booking_state:"CANCELLED"},technical={...row,booking_id:"66666666-6666-4666-8666-666666666666",consultation_state:"TECHNICAL_FAILURE"},completed={...row,booking_id:"77777777-7777-4777-8777-777777777777",booking_state:"COMPLETED",consultation_state:"COMPLETED"},held={...row,booking_id:"88888888-8888-4888-8888-888888888888",booking_state:"HELD"};
 const groups=specialistWorkspaceGroups([confirmed,cancelled,technical,completed,held],Date.parse(start)-60000);
 assert.deepEqual(groups.upcoming,[confirmed]);assert.deepEqual(groups.history,[cancelled,technical]);assert.deepEqual(groups.completed,[completed]);assert.deepEqual(groups.pending,[held]);
 assert.equal(specialistConsultationMayInspect(cancelled),false);assert.equal(specialistConsultationMayInspect(technical),true);assert.equal(specialistConsultationMayEnter(technical,Date.parse(start)),false);assert.equal(specialistConsultationMayEnter(confirmed,Date.parse(start)),true);
 assert.throws(()=>parseSpecialistWorkspace({...view,identity_id:foreign},range,actor));assert.throws(()=>parseSpecialistWorkspace({...view,until:start},range,actor));assert.throws(()=>parseSpecialistWorkspace({...view,entries:[row,row]},range,actor));
 assert.throws(()=>parseSpecialistWorkspace({...view,entries:[{...row,booking_id:"javascript:alert(1)"}]},range,actor));
 const safe=parseSpecialistWorkspace({...view,entries:[{...row,private_evidence:"never retain"}]},range,actor);assert.equal("private_evidence" in safe.entries[0],false);
});
test("native signed workspace fences account swap before/after list and uses owner header",async()=>{
 for(const mode of ["success","switch","wrong-envelope","cancelled","background"]){
  let reads=0,active=true;
  const send:typeof fetch=async(url,init)=>{
   assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
   const p=new URL(String(url));
   if(p.pathname==="/v1/mobile/workspaces") {reads++;return Response.json(workspace(mode==="switch"&&reads===2?foreign:actor));}
   assert.equal(p.pathname,"/v1/specialist/workspace");assert.equal(new Headers(init?.headers).get("X-Specialist-Workspace-Identity"),actor);
   if(mode==="background")active=false;
   return Response.json(mode==="wrong-envelope"?{...view,identity_id:foreign}:mode==="cancelled"?{...view,entries:[{...row,booking_state:"CANCELLED"}]}:view);
  };
  const result=readNativeSpecialistWorkspace(session,month,()=>active,actor,send);
  if(["success","cancelled"].includes(mode)){const got=await result;assert.equal(got.identity_id,actor);assert.equal(reads,2);if(mode==="cancelled")assert.equal(specialistWorkspaceGroups(got.entries,Date.parse(start)).history.length,1);}
  else await assert.rejects(result);
 }
});
test("native owned consultation entry requires exact specialist role and current appointment",async()=>{
 for(const mode of ["success","client-role","time-changed","stale-state","switch-after-ready","cancelled"]){
  let reads=0,readyReads=0;
  const send:typeof fetch=async(url,init)=>{
   const p=new URL(String(url));assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
   if(p.pathname==="/v1/mobile/workspaces"){reads++;return Response.json(workspace(mode==="switch-after-ready"&&reads===3?foreign:actor));}
   if(p.pathname==="/v1/specialist/workspace")return Response.json(mode==="cancelled"?{...view,entries:[{...row,booking_state:"CANCELLED"}]}:view);
   assert.equal(p.pathname,"/v1/consultations/"+booking+"/ready");assert.equal(new Headers(init?.headers).get("X-Consultation-Participant-Identity"),actor);readyReads++;
   return Response.json({booking_id:booking,role:mode==="client-role"?"CLIENT":"SPECIALIST",booking_state:mode==="stale-state"?"CANCELLED":"CONFIRMED",opens_at:"2029-01-15T11:45:00Z",closes_at:mode==="time-changed"?"2029-01-15T14:00:00Z":end});
  };
  const result=inspectNativeSpecialistConsultation(session,month,booking,actor,()=>true,send);
  if(mode==="success"){assert.equal((await result).readiness.role,"SPECIALIST");assert.equal(reads,3);assert.equal(readyReads,1);}
  else{await assert.rejects(result);if(mode==="cancelled")assert.equal(readyReads,0);}
 }
});

test("native workspace times out a hung owner read without permitting later stale publication",async()=>{
 let release:(value:Response)=>void=()=>{};
 let transportSignal:AbortSignal|undefined|null;
 const delayed:typeof fetch=async(_url,init)=>{transportSignal=init?.signal;return new Promise<Response>(resolve=>{release=resolve;});};
 await assert.rejects(readNativeSpecialistWorkspace(session,month,()=>true,actor,delayed,15),/WORKSPACE_TIMEOUT/);
 assert.equal(transportSignal?.aborted,true);
 release(Response.json(workspace(actor)));
});
