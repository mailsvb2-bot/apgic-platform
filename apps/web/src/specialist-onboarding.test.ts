import {test} from "node:test";
import assert from "node:assert/strict";
import {beginOnboardingSession,confirmOnboarding,readOnboarding,SPECIALIST_ONBOARDING_PROTOCOL,SPECIALIST_ONBOARDING_IDENTITY,type SpecialistProfile} from "../../../packages/contracts/src/specialist-onboarding.ts";

const owner="11111111-1111-4111-8111-111111111111",foreign="22222222-2222-4222-8222-222222222222";
const profile:SpecialistProfile={id:"synthetic-profile",identity_id:owner,display_name:"Synthetic name",profession_code:"PSYCHOLOGIST",profile_complete:true,review_state:"PENDING",capabilities:[],evidence:[],published_topics:[]};
const path="/v1/specialist/profile/confirmed-owner";
const action={kind:"profile" as const,name:profile.display_name,profession:profile.profession_code};
function signed(body:unknown,status=200,who=owner){return new Response(JSON.stringify(body),{status,headers:{[SPECIALIST_ONBOARDING_PROTOCOL]:"1",[SPECIALIST_ONBOARDING_IDENTITY]:who}});}
test("legacy unversioned read cannot enable an owner-scoped mutation",async()=>{
 await assert.rejects(()=>readOnboarding(async()=>new Response(JSON.stringify(profile))),/защищённый профиль/);
 await assert.rejects(()=>readOnboarding(async()=>signed({...profile,identity_id:foreign},200,foreign),owner),/Сессия специалиста изменилась/);
});
test("lost profile acknowledgement is read back once through the same signed scope",async()=>{
 const calls:string[]=[];
 const result=await confirmOnboarding(async(p,init)=>{
  calls.push(p);assert.equal(new Headers(init?.headers).get(SPECIALIST_ONBOARDING_IDENTITY),owner);
  if(init?.method==="PUT")throw Error("lost acknowledgement");
  return signed(profile);
 },owner,action,path,{method:"PUT"},()=>true);
 assert.equal(result.acknowledged,false);assert.equal(result.scope.profile?.id,profile.id);assert.deepEqual(calls,[path,path]);
});
test("definitive stale owner rejection is never replayed",async()=>{
 let count=0;
 await assert.rejects(()=>confirmOnboarding(async()=>{count++;return signed({message_safe:"Сессия специалиста изменилась."},403)},owner,action,path,{method:"PUT"},()=>true),/Сессия специалиста изменилась/);
 assert.equal(count,1);
});
test("anonymous bootstrap establishes and reads exact empty scope before any profile mutation",async()=>{
 const calls:string[]=[];
 const value=await beginOnboardingSession(async(p,init)=>{
  calls.push(p);
  if(init?.method==="POST")return signed({identity_id:owner,session_ready:true});
  assert.equal(new Headers(init?.headers).get(SPECIALIST_ONBOARDING_IDENTITY),owner);
  return signed({code:"SPECIALIST_PROFILE_NOT_FOUND"},404);
 },()=>true);
 assert.deepEqual(value,{identity:owner,profile:null});assert.deepEqual(calls,["/v1/specialist/profile/session",path]);
});
test("in-flight owner invalidation rejects response without readback or repeat",async()=>{
 let current=true,count=0;
 await assert.rejects(()=>confirmOnboarding(async()=>{count++;current=false;return signed(profile)},owner,action,path,{method:"PUT"},()=>current),/Сессия специалиста изменилась/);
 assert.equal(count,1);
});
