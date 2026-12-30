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

test("native subscription read is exact, signed, current-owner-bound and read-only",async()=>{
 const {subscriptionHistoryPath,subscriptionHistoryPage}=await import("../../../packages/contracts/src/store-subscription-history.ts");
 const owner="00000000-0000-4000-8000-000000000002",foreign="00000000-0000-4000-8000-000000000099";
 const path=subscriptionHistoryPath();
 const payload={identity_id:owner,scope:"EXTERNAL_STORE_SUBSCRIPTIONS",observed_at:"2026-12-25T13:00:00Z",items:[]};
 const send:typeof fetch=async(url,init)=>{assert.equal(url,session.baseURL+path);assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);assert.equal(init?.cache,"no-store");return new Response(JSON.stringify(payload));};
 const own=await readPersonalSessionJSON(session,path,{},()=>true,send);
 assert.equal(subscriptionHistoryPage(own,owner).identity_id,owner);
 assert.throws(()=>subscriptionHistoryPage(own,foreign),/SUBSCRIPTION_SESSION_CHANGED/);
 const blocked:typeof fetch=async()=>{assert.fail("subscription request escaped the read-only owner path");};
 for(const [target,init] of [[path,{method:"POST"}],[path,{body:"{}"}],["/v1/finance/ai-packages?limit=20",{method:"POST"}],["/v1/finance/orders?limit=20",{}],["/v1/finance/subscriptions/../orders?limit=20",{}]] as const)await assert.rejects(readPersonalSessionJSON(session,target,init,()=>true,blocked),/PERSONAL_REQUEST_INVALID/);
 let release!:(response:Response)=>void,current=true;
 const pending=readPersonalSessionJSON(session,path,{},()=>current,async()=>new Promise<Response>(resolve=>release=resolve));
 current=false;release(new Response(JSON.stringify(payload)));await assert.rejects(pending,/PERSONAL_SESSION_CHANGED/);
 for(const status of [401,403]){const revoked=await readPersonalSessionJSON(session,path,{},()=>true,async()=>new Response(null,{status}));assert.throws(()=>subscriptionHistoryPage(revoked,owner),/SUBSCRIPTION_SESSION_CHANGED/);}
 const unavailable=await readPersonalSessionJSON(session,path,{},()=>true,async()=>new Response(null,{status:503}));assert.throws(()=>subscriptionHistoryPage(unavailable,owner),/SUBSCRIPTION_HISTORY_UNAVAILABLE/);
});

test("native consultation package preparation uses the signed client owner and never claims payment or service access",async()=>{
 const {consultationPackagePath,consultationPackageBlocked,consultationPackageReadback,requireConsultationPackagePreparation}=await import("../../../packages/contracts/src/consultation-package.ts");
 const actor="00000000-0000-4000-8000-000000000001",product="00000000-0000-4000-8000-000000000002",offer="00000000-0000-4000-8000-000000000003";
 const terms={id:actor,product_id:product,product_name:"Пакет",specialist_offer_id:offer,service_name:"Консультация",revision:1,session_units:5,validity_days:90,amount_minor:825000,currency:"RUB",created_at:"2026-12-25T13:00:00Z",eligible:true,planned_unit_amounts_minor:[150000,160000,170000,170000,175000]};
 const preparation={id:offer,identity_id:actor,terms,state:"PREPARED",expires_at:"2026-12-25T13:10:00Z",checkout_state:consultationPackageBlocked,order_created:false,service_access:false};
 const view={identity_id:actor,checkout_state:consultationPackageBlocked,offers:[terms],preparations:[preparation],current_preparations:[preparation]};
 const reply=await readPersonalSessionJSON(session,consultationPackagePath,{},()=>true,async(url,init)=>{assert.equal(url,session.baseURL+consultationPackagePath);assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);return new Response(JSON.stringify(view));});
 const read=consultationPackageReadback(reply.status,reply.value,actor);
 assert.equal(read.preparations[0].service_access,false);
 assert.deepEqual(read.offers[0].planned_unit_amounts_minor,terms.planned_unit_amounts_minor);
 assert.throws(()=>requireConsultationPackagePreparation({...preparation,terms:{...terms,planned_unit_amounts_minor:[1,2,3,4,5]}},actor),/INVALID/);
 const prepared=await readPersonalSessionJSON(session,consultationPackagePath+`/${product}/preparation`,{method:"POST",headers:{"Idempotency-Key":"synthetic-package-key","X-APGIC-Request":"consultation-package-v1"},body:JSON.stringify({terms_id:actor})},()=>true,async(url,init)=>{assert.equal(url,session.baseURL+consultationPackagePath+`/${product}/preparation`);assert.equal(new Headers(init?.headers).get("X-APGIC-Request"),"consultation-package-v1");return new Response(JSON.stringify(preparation),{status:201});});
 assert.equal(requireConsultationPackagePreparation(prepared.value,actor).order_created,false);
 assert.throws(()=>requireConsultationPackagePreparation({...preparation,identity_id:product},actor),/SESSION_CHANGED/);
 assert.throws(()=>requireConsultationPackagePreparation({...preparation,service_access:true},actor),/INVALID/);
});

test("personal Academy history allows only exact signed GET surfaces",async()=>{
 const id="00000000-0000-4000-8000-000000000008",base="/v1/academy/bank/orders";
 for(const path of [base,base+"?cursor="+id,base+"/"+id]){
  const reply=await readPersonalSessionJSON(session,path,{},()=>true,async(url,init)=>{
   assert.equal(url,session.baseURL+path);assert.equal(init?.cache,"no-store");return new Response("{}",{status:200});});
  assert.equal(reply.status,200);
 }
 const denied:typeof fetch=async()=>{assert.fail("private read escaped exact route");};
 for(const [path,init] of [[base,{method:"POST"}],[base+"/"+id,{method:"POST"}],[base,{body:"{}"}],[base+"/../orders",{}],[base+"?cursor="+id+"&extra=1",{}],["/v1/academy/courses/"+id+"/checkout",{}]] as const)
  await assert.rejects(readPersonalSessionJSON(session,path,init,()=>true,denied),/PERSONAL_REQUEST_INVALID/);
});

 test("native history continuation binds signed expected owner and handles stale anchor",async()=>{
 const {readPersonalHistoryPage}=await import("./client-personal-session.ts");
 const owner="123e4567-e89b-42d3-a456-426614174000";
 const view={identity_id:owner,as_of:"2026-10-12T10:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
 let calls=0;
 const ok=await readPersonalHistoryPage(session,owner,"opaque cursor",()=>true,async(url,init)=>{
  calls++;assert.equal(url,session.baseURL+"/v1/client/personal?history_cursor=opaque%20cursor");assert.equal(new Headers(init?.headers).get("X-Client-Personal-Identity"),owner);assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);assert.equal(init?.cache,"no-store");return Response.json(view);
 });assert.equal(ok.identity_id,owner);assert.equal(calls,1);
 await assert.rejects(readPersonalHistoryPage(session,owner,"old",()=>true,async()=>new Response(null,{status:409})),{status:409});
 await assert.rejects(readPersonalHistoryPage(session,owner,"old",()=>true,async()=>new Response(null,{status:403})),{status:403});
 await assert.rejects(readPersonalHistoryPage(session,owner,"old",()=>true,async()=>Response.json({...view,identity_id:"123e4567-e89b-42d3-a456-426614174099"})),{status:403});
});
