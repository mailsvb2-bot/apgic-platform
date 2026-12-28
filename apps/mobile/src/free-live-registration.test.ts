import assert from "node:assert/strict";
import test from "node:test";
import {changeFreeRegistration,freeRegistrationMutationPath,type FreeRegistrationScope} from "../../../packages/contracts/src/free-live-registration.ts";
import type {LiveRegistration} from "../../../packages/contracts/src/r9-live-events.ts";
import {changeNativeFreeRegistration} from "./native-live-registration-client.ts";

const identity="123e4567-e89b-42d3-a456-426614174001",event="123e4567-e89b-42d3-a456-426614174002",id="123e4567-e89b-42d3-a456-426614174003";
const old:LiveRegistration={id,event_id:event,identity_id:identity,state:"CANCELLED",registered_at:"2030-01-01T10:00:00.123456Z",event_state:"PUBLISHED"};
const newEpisode:LiveRegistration={...old,state:"REGISTERED",registered_at:"2030-01-01T10:00:00.123457Z"};
const scope=(registration:LiveRegistration|null,owner=identity,conditional=true):FreeRegistrationScope=>({identity:owner,registration,conditional});
test("initial free participation reconciles lost acknowledgement via signed current GET without duplicate POST",async()=>{
 let selected=scope(null),posts=0,reads=0;
 const result=await changeFreeRegistration(event,selected,"registrations",()=>true,async()=>{reads++;return selected;},async headers=>{
  assert.deepEqual(headers,{"X-Live-Identity":identity,"X-Live-Registration":"ABSENT"});
  posts++;selected=scope(newEpisode);throw Error("transport lost after successful commit");
 });
 assert.equal(result.id,id);assert.equal(result.state,"REGISTERED");assert.equal(posts,1);assert.equal(reads,2);
});
test("re-registration binds exact previous microsecond episode and receipt",async()=>{
 let selected=scope(old),posts=0;
 const result=await changeFreeRegistration(event,selected,"registrations",()=>true,async()=>selected,async headers=>{
  posts++;assert.deepEqual(headers,{"X-Live-Identity":identity,"X-Live-Registration":id,"X-Live-Registered-At":old.registered_at});
  selected=scope(newEpisode);return newEpisode;
 });
 assert.equal(result.registered_at,newEpisode.registered_at);assert.equal(posts,1);
 let attempted=0;
 await assert.rejects(changeFreeRegistration(event,scope(old),"registrations",()=>true,async()=>scope({...old,registered_at:newEpisode.registered_at}),async()=>{attempted++;return old;}),/LIVE_REGISTRATION_CHANGED/);
 assert.equal(attempted,0);
});
test("withdrawal cannot cancel a newer incarnation or accept missing readback",async()=>{
 let posted=0;
 await assert.rejects(changeFreeRegistration(event,scope({...old,state:"REGISTERED"}),"unregister",()=>true,async()=>scope(newEpisode),async()=>{posted++;return old;}),/LIVE_REGISTRATION_CHANGED/);
 assert.equal(posted,0);
 let selected=scope(newEpisode);
 const canceled={...newEpisode,state:"CANCELLED" as const};
 assert.equal((await changeFreeRegistration(event,selected,"unregister",()=>true,async()=>selected,async()=>{posted++;selected=scope(canceled);throw Error("lost ACK");})).state,"CANCELLED");
 assert.equal(posted,1);
 selected=scope(newEpisode);
 await assert.rejects(changeFreeRegistration(event,selected,"unregister",()=>true,async()=>selected,async()=>{selected=scope(null);throw Error("lost ACK");}),/LIVE_REGISTRATION_UNCONFIRMED/);
});
test("old server capability, foreign account, revocation and active generation fail closed",async()=>{
 let posts=0;
 for(const latest of [scope(null,identity,false),scope(null,"123e4567-e89b-42d3-a456-426614174009")]){
  await assert.rejects(changeFreeRegistration(event,scope(null),"registrations",()=>true,async()=>latest,async()=>{posts++;return newEpisode;}));
 }
 await assert.rejects(changeFreeRegistration(event,scope(null,identity,false),"registrations",()=>true,async()=>scope(null),async()=>{posts++;return newEpisode;}));
 assert.equal(posts,0);
 let reads=0;
 await assert.rejects(changeFreeRegistration(event,scope(null),"registrations",()=>true,async()=>{reads++;return scope(null);},async()=>{posts++;throw Object.assign(Error("revoked"),{status:403});}));
 assert.equal(reads,1);assert.equal(posts,1);
 let current=true;
 await assert.rejects(changeFreeRegistration(event,scope(null),"registrations",()=>current,async()=>scope(null),async()=>{current=false;return newEpisode;}),/LIVE_REGISTRATION_SESSION_CHANGED/);
});
test("mismatched receipt or same-millisecond different episode never announces success",async()=>{
 let selected=scope(old);
 await assert.rejects(changeFreeRegistration(event,selected,"registrations",()=>true,async()=>selected,async()=>{selected=scope(newEpisode);return {...newEpisode,id:identity};}));
 selected=scope(old);
 await assert.rejects(changeFreeRegistration(event,selected,"registrations",()=>true,async()=>selected,async()=>{
  selected=scope({...newEpisode,registered_at:"2030-01-01T10:00:00.123458Z"});return newEpisode;
 }),/LIVE_REGISTRATION_UNCONFIRMED/);
});

test("mixed native rollout never sends an unguarded legacy POST even after upgraded GET",async()=>{
 const personal={identity_id:identity,as_of:"2030-01-01T10:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"Europe/Moscow"},upcoming:[],history:[],requests:[]};
 const session={baseURL:"https://apgic.example",sessionCookie:"__Host-apgic_session=synthetic"};
 const registrationPath="/v1/live-events/"+event+"/registration";
 for(const method of ["unregister","registrations"] as const){
  const before=method==="registrations"?old:newEpisode;
  let posts=0,legacyPosts=0,reads=0;
  let live={...before};
  const newer={...newEpisode,registered_at:"2030-01-01T10:00:00.123458Z"};
  const legacyPath="/v1/live-events/"+event+"/"+method;
  const send:typeof fetch=async(input,init)=>{
   const path=new URL(String(input)).pathname;
   if(path==="/v1/client/personal")return Response.json(personal);
   if(path===registrationPath){
    reads++;const snapshot={...live};
    // Another device changes the episode immediately after the preflight
    // read, before the next request reaches the old mutation node.
    live={...newer};
    return Response.json(snapshot,{headers:{"X-Live-Registration-Conditional":"v1"}});
   }
   assert.equal(init?.method,"POST");
   if(path===legacyPath){
    legacyPosts++;
    // Old mutation owner ignores expectation headers and can cancel the
    // newer active episode, even though its receipt is later rejected.
    if(method==="unregister")live={...live,state:"CANCELLED"};
    return Response.json(live,{status:method==="registrations"?201:200});
   }
   assert.equal(path,freeRegistrationMutationPath(event,method));
   assert.equal(path,legacyPath+"/conditional-v1");
   assert.equal(new Headers(init?.headers).get("X-Live-Registration"),id);
   posts++;
   // Different, old backend for the mutation: only legacy paths exist.
   return new Response(null,{status:404});
  };
  const outcome=await changeNativeFreeRegistration(session,event,scope({...before}),method,()=>true,send).then(()=>null,e=>e);
  assert.equal(legacyPosts,0,"old mutation path was invoked");
  assert.deepEqual(live,newer,"newer episode was changed");
  assert.match(String(outcome),/LIVE_REGISTRATION_UNAVAILABLE/);
  assert.equal(posts,1);assert.equal(reads,1);
 }
});
test("native versioned POST lost ACK is recovered by GET, never legacy or another POST",async()=>{
 const personal={identity_id:identity,as_of:"2030-01-01T10:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"Europe/Moscow"},upcoming:[],history:[],requests:[]};
 let state={...old},posts=0,reads=0;
 const send:typeof fetch=async(input,init)=>{
  const path=new URL(String(input)).pathname;
  if(path==="/v1/client/personal")return Response.json(personal);
  if(path==="/v1/live-events/"+event+"/registration"){reads++;return Response.json(state,{headers:{"X-Live-Registration-Conditional":"v1"}});}
  assert.equal(init?.method,"POST");assert.equal(path,"/v1/live-events/"+event+"/registrations/conditional-v1");
  assert.equal(new Headers(init?.headers).get("X-Live-Registered-At"),old.registered_at);
  posts++;state={...newEpisode};throw Error("lost ACK after exact mutation");
 };
 const result=await changeNativeFreeRegistration({baseURL:"https://apgic.example"},event,scope(old),"registrations",()=>true,send);
 assert.equal(result.registered_at,newEpisode.registered_at);assert.equal(posts,1);assert.equal(reads,2);
});
