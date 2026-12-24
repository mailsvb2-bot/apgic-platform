import assert from "node:assert/strict";
import test from "node:test";
import {createConsultationViewAuthority} from "../../../packages/contracts/src/consultation-access.ts";
import {readPersonalSessionJSON,readPersonalBookingScope} from "./client-personal-session.ts";
const session={baseURL:"https://apgic.example",sessionCookie:"session=synthetic-owner"};
test("personal history and deletion factor use one signed session and no cache",async()=>{
  for(const [path,method,value] of [
    ["/v1/client/personal?history_cursor=old","GET",undefined],
    ["/v1/client/account-deletion-requests/factor/enroll","POST",{acknowledge:true}],
    ["/v1/client/account-deletion-requests/reconfirm","POST",{confirm:true}],
  ] as const){
    const send=(async(url,options)=>{
      assert.equal(url,session.baseURL+path);
      assert.equal(options?.credentials,"include");assert.equal(options?.cache,"no-store");
      assert.equal(new Headers(options?.headers).get("Cookie"),session.sessionCookie);
      assert.equal(options?.method,method);
      if(value)assert.deepEqual(JSON.parse(String(options?.body)),value);
      return new Response(JSON.stringify({id:"synthetic-receipt"}),{status:200});
    }) as typeof fetch;
    const result=await readPersonalSessionJSON(session,path,{method,...(value?{body:JSON.stringify(value)}:{})},()=>true,send);
    assert.deepEqual(result.value,{id:"synthetic-receipt"});
  }
});
test("stale 401 from previous account cannot trigger a new fetch using that account",async()=>{
  const authority=createConsultationViewAuthority();
  let resolve!: (r:Response)=>void,calls=0;
  const send=(async()=>{calls++;return await new Promise<Response>(r=>resolve=r);}) as typeof fetch;
  const pending=readPersonalSessionJSON(session,"/v1/client/personal?history_cursor=old",{},authority.capture(),send);
  authority.invalidate();resolve(new Response(null,{status:401}));
  await assert.rejects(pending,/PERSONAL_SESSION_CHANGED/);
  assert.equal(calls,1);
});
test("stale first-time factor secret cannot be revealed after account change during JSON parse",async()=>{
  const authority=createConsultationViewAuthority();
  let release!: (v:unknown)=>void;
  let entered!: ()=>void;
  const parsing=new Promise<void>(r=>entered=r);
  const send=(async()=>({ok:true,status:200,json:()=>{entered();return new Promise<unknown>(r=>release=r);}} as Response)) as typeof fetch;
  const pending=readPersonalSessionJSON(session,"/v1/client/account-deletion-requests/factor/enroll",{method:"POST"},authority.capture(),send);
  await parsing;authority.invalidate();release({secret_base32:"synthetic-secret"});
  await assert.rejects(pending,/PERSONAL_SESSION_CHANGED/);
});
test("invalid session or cross-origin path must not issue account-management commands",async()=>{
  const send=(()=>{assert.fail("request escaped current client authority");}) as typeof fetch;
  await assert.rejects(readPersonalSessionJSON(session,"/v1/client/account-deletion-requests/reconfirm",{method:"POST"},()=>false,send),/PERSONAL_SESSION_CHANGED/);
  for(const path of ["https://other.example/v1/client/personal","//other.example/v1/client/personal","/v1/client/../../admin"])
    await assert.rejects(readPersonalSessionJSON(session,path,{},()=>true,send),/PERSONAL_REQUEST_INVALID/);
});


test("scoped 404 revalidation distinguishes same owner, foreign session and unavailable authority",async()=>{
 const {personalBookingScope}=await import("../../../packages/contracts/src/client-personal.ts");
 const identity="123e4567-e89b-42d3-a456-426614174000",foreign="123e4567-e89b-42d3-a456-426614174098",booking="123e4567-e89b-42d3-a456-426614174001";
 const own={identity_id:identity,as_of:"2026-12-24T11:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[{booking_id:booking,state:"CONFIRMED",starts_at:"2027-01-03T10:00:00Z",ends_at:"2027-01-03T11:00:00Z",specialist_name:"synthetic",specialist_profession:"PSYCHOLOGIST"}],history:[],requests:[]};
 const reply=(value:unknown,status=200)=>new Response(JSON.stringify(value),{status});
 const same=await readPersonalBookingScope(session,()=>true,async(url,init)=>{assert.equal(url,session.baseURL+"/v1/client/personal");assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);return reply(own);});
 assert.equal(personalBookingScope(same,identity,booking),"OWNED");
 const another=await readPersonalBookingScope(session,()=>true,async()=>reply({...own,identity_id:foreign}));
 assert.equal(personalBookingScope(another,identity,booking),"SESSION_CHANGED");
 assert.equal(personalBookingScope({...same,upcoming:[]},identity,booking),"BOOKING_REMOVED");
 await assert.rejects(readPersonalBookingScope(session,()=>true,async()=>reply({},401)),/SCOPE_SESSION_LOST/);
 await assert.rejects(readPersonalBookingScope(session,()=>true,async()=>reply({},503)),/SCOPE_UNAVAILABLE/);
 let abortSignal:AbortSignal|undefined;
 await assert.rejects(readPersonalBookingScope(session,()=>true,async(_,init)=>{abortSignal=init?.signal??undefined;return new Promise<Response>(()=>{});},5),/SCOPE_UNAVAILABLE/);
 assert.equal(abortSignal?.aborted,true);
 let current=true,release!:(r:Response)=>void;
 const pending=readPersonalBookingScope(session,()=>current,async()=>new Promise<Response>(r=>release=r));
 current=false;release(reply(own));await assert.rejects(pending,/PERSONAL_SESSION_CHANGED/);
});
