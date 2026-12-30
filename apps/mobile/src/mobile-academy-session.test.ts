import assert from "node:assert/strict";
import test from "node:test";
import {AcademyAccessError,academyOptional,academySessionRejected} from "./mobile-academy-session.ts";

test("401 is a non-optional Academy identity boundary",async()=>{
 const failure=new AcademyAccessError(401,"UNAUTHORIZED");
 assert.equal(academySessionRejected(failure),true);
 await assert.rejects(academyOptional(Promise.reject(failure),{items:[]}),error=>error===failure);
 assert.equal(academySessionRejected(new AcademyAccessError(403,"ACCESS_DENIED")),false);
 assert.equal(academySessionRejected(new Error("network offline")),false);
});
test("non-auth optional Academy metadata errors preserve normal fallback",async()=>{
 const value={items:[] as string[]};
 assert.deepEqual(await academyOptional(Promise.reject(new Error("offline")),value),value);
 assert.deepEqual(await academyOptional(Promise.resolve({items:["cohort"]}),value),{items:["cohort"]});
});

import {academyReadWithDeadline} from "./mobile-academy-session.ts";
import {academyCanRequestEnrollment,academyEnrollmentIsActive,academyEnrollmentStillActive} from "../../../packages/contracts/src/academy-access.ts";

test("free catalog courses permit the canonical enroll request, paid courses require verified access",()=>{
 assert.equal(academyCanRequestEnrollment({id:"free",access_mode:"FREE"},[]),true);
 assert.equal(academyCanRequestEnrollment({id:"paid",access_mode:"PAID"},[]),false);
 assert.equal(academyCanRequestEnrollment({id:"paid",access_mode:"PAID"},["paid"]),true);
 assert.equal(academyCanRequestEnrollment({id:"unknown"},[]),false);
});

test("successful enrollment readback revoking or replacing the exact version closes the lesson projection",()=>{
 const active={id:"e1",version_id:"v1",state:"ACTIVE",access_state:"ACTIVE"};
 assert.equal(academyEnrollmentStillActive(active,[active]),true);
 assert.equal(academyEnrollmentStillActive(active,[{...active,state:"COMPLETED"}]),true);
 assert.equal(academyEnrollmentStillActive(active,[{...active,access_state:"REVOKED"}]),false);
 assert.equal(academyEnrollmentStillActive(active,[{...active,version_id:"v2"}]),false);
 assert.equal(academyEnrollmentStillActive(active,[]),false);
 assert.equal(academyEnrollmentIsActive({...active,state:"REVOKED"}),false);
});

test("optional native course metadata cannot hide an enrollment authority denial",async()=>{
 const denied=new AcademyAccessError(403,"revoked");
 await assert.rejects(academyOptional(Promise.reject(denied),{items:[]},true),error=>error===denied);
 assert.deepEqual(await academyOptional(Promise.reject(new Error("temporary")), {items:[]},true),{items:[]});
});

test("slow native Academy metadata deadlines abort the exact request and allow fallback",async()=>{
 let signal:AbortSignal|undefined;
 const result=await academyOptional(academyReadWithDeadline(s=>{
  signal=s;return new Promise<never>(()=>{});
 },20),{items:[]},true);
 assert.equal(signal?.aborted,true);
 assert.deepEqual(result,{items:[]});
});

import {readAcademyLearning} from "../../../packages/contracts/src/academy-access.ts";

test("shared learner read retains lessons during ordinary history outage but denies revoked enrollment",async()=>{
 const paths:string[]=[];
 const fake=async<T,>(path:string,essential:boolean):Promise<T>=>{
  paths.push(path+":"+essential);
  if(path.endsWith("/learn"))return {lessons:[{id:"lesson"}]} as T;
  if(path.endsWith("/attempts"))throw new Error("service unavailable");
  if(path.endsWith("/cohorts"))return {cohorts:[]} as T;
  return {appeals:[]} as T;
 };
 const result=await readAcademyLearning<{id:string},unknown,unknown,unknown>("e1",fake);
 assert.deepEqual(result.lessons,[{id:"lesson"}]);assert.equal(result.history.ok,false);
 assert.equal(result.groups.ok,true);
 assert.ok(paths.includes("/v1/academy/enrollments/e1/learn:true"));
 assert.ok(paths.includes("/v1/academy/enrollments/e1/attempts:false"));
 for(const status of [401,402,403,404]){
  const rejected=async<T,>(path:string,essential:boolean):Promise<T>=>{
   if(path.endsWith("/attempts"))throw new AcademyAccessError(status,"access denied");
   return fake<T>(path,essential);
  };
  await assert.rejects(readAcademyLearning("e1",rejected),error=>error instanceof AcademyAccessError&&error.status===status);
 }
});

import {academyMutationReadback} from "./mobile-academy-session.ts";
import {academyConfirmedLessonPath} from "../../../packages/contracts/src/academy-lesson-completion.ts";

test("native video completion uses canonical endpoint and server-recorded readback, not player ended",async()=>{
 const enrollment="11111111-1111-4111-8111-111111111111",lesson="22222222-2222-4222-8222-222222222222";
 const path=academyConfirmedLessonPath(enrollment,lesson);
 assert.equal(path,"/v1/academy/enrollments/"+enrollment+"/lessons/"+lesson+"/complete/confirmed-owner");
 const writes:string[]=[];
 let complete=false,delivered=false;
 const write=async()=>{
  writes.push(path);
  if(!delivered)throw new AcademyAccessError(403,"Недостаточно полномочий.");
  complete=true;return {state:"COMPLETED"};
 };
 const read=async<T,>(path:string):Promise<T>=>{
  if(path.endsWith("/learn"))return {lessons:[{id:lesson,completed:complete}]} as T;
  if(path.endsWith("/attempts"))return {attempts:[]} as T;
  if(path.endsWith("/appeals"))return {appeals:[]} as T;
  if(path.endsWith("/cohorts"))return {cohorts:[]} as T;
  throw new Error("not a canonical Academy read");
 };
 const readback=()=>readAcademyLearning<{id:string;completed:boolean},unknown,unknown,unknown>(enrollment,read);
 const premature=await academyMutationReadback(()=>true,write,readback);
 assert.ok(premature&&"error" in premature);
 assert.equal(premature.projection.lessons[0]?.completed,false);
 delivered=true;
 const confirmed=await academyMutationReadback(()=>true,write,readback);
 assert.ok(confirmed&&!("error" in confirmed));
 assert.equal(confirmed.projection.lessons[0]?.completed,true);
 assert.deepEqual(writes,[path,path]);
});

test("native learner writes cannot reopen a closed projection or report stale certificate",async()=>{
 let active=true,release!:()=>void,reads=0;
 const pending=academyMutationReadback(()=>active,async()=>{
  await new Promise<void>(resolve=>{release=resolve;});
  return {verification_url:"private-old-certificate"};
 },async()=>{reads++;return {id:"old"};});
 active=false;release();
 assert.equal(await pending,null);
 assert.equal(reads,0);
 active=true;
 let releaseRead!:()=>void;
 let startRead!:()=>void; const started=new Promise<void>(resolve=>{startRead=resolve;});
 const refreshing=academyMutationReadback(()=>active,async()=>({ok:true}),async()=>{
  startRead();await new Promise<void>(resolve=>{releaseRead=resolve;});
  return {id:"old"};
 });
 await started;active=false;releaseRead();
 assert.equal(await refreshing,null);
});

test("failed readback after committed write is not a confirmed learning projection",async()=>{
 let writes=0;
 for(const status of [401,402,403,404]){
  const rejected=new AcademyAccessError(status,"access denied");
  await assert.rejects(academyMutationReadback(()=>true,async()=>{writes++;return {state:"COMPLETED"};},async()=>{throw rejected;}),e=>e===rejected);
 }
 assert.equal(writes,4);
 let read=false;
 await assert.rejects(academyMutationReadback(()=>true,async()=>{throw new AcademyAccessError(401,"session expired");},async()=>{read=true;return null;}));
 assert.equal(read,false);
 assert.equal(await academyMutationReadback(()=>false,async()=>{throw new Error("must not write");},async()=>{throw new Error("must not read");}),null);
});

test("a hung native write is bounded and reads server truth without submitting twice",async()=>{
 let signals:AbortSignal[]=[];
 let readbacks=0;
 const result=await academyMutationReadback(()=>true,signal=>{
  signals.push(signal);return new Promise<never>(()=>{});
 },async()=>{
  readbacks++;return {lessons:[{id:"lesson",completed:true}]};
 },10);
 assert.ok(result&&"error" in result);
 assert.equal(result.projection.lessons[0]?.completed,true);
 assert.equal(signals.length,1);
 assert.equal(signals[0]?.aborted,true);
 assert.equal(readbacks,1);
});

import {watchAcademyEnrollment} from "../../../packages/contracts/src/academy-access.ts";

test("visible Academy learner continuously rechecks exact entitlement and stops on revoked or replaced version",async()=>{
 const active={id:"e1",version_id:"v1",state:"ACTIVE",access_state:"ACTIVE"};
 for(const changed of [{...active,access_state:"REVOKED"},{...active,version_id:"v2"},{...active,version_id:""}]){
  let reads=0,verified=0;
  let finish!:(value:unknown)=>void;
  const denied=new Promise(resolve=>{finish=resolve;});
  const stop=watchAcademyEnrollment(active,async()=>{
   reads++;return {enrollments:[reads===1?active:changed]};
  },()=>true,()=>{verified++;},(error,list)=>finish({error,list}),2,50);
  const output=await denied as {error:Error;list:unknown[]};
  assert.equal(output.error.message,"ACADEMY_ENROLLMENT_NOT_CURRENT");
  assert.deepEqual(output.list,[changed]);
  assert.equal(verified,1);assert.equal(reads,2);
  stop();
 }
});

test("visible Academy entitlement check fails closed on timeout or session rejection",async()=>{
 const active={id:"e1",version_id:"v1",state:"ACTIVE",access_state:"ACTIVE"};
 for(const hang of [false,true]){
  let signal:AbortSignal|undefined,verified=0,finish!:(value:unknown)=>void;
  const denied=new Promise(resolve=>{finish=resolve;});
  const stop=watchAcademyEnrollment(active,async s=>{
   signal=s;
   if(hang)return new Promise<never>(()=>{});
   throw new AcademyAccessError(401,"CLIENT_SESSION_REQUIRED");
  },()=>true,()=>{verified++;},error=>finish(error),2,10);
  const error=await denied;
  assert.equal(verified,0);assert.equal(signal?.aborted,true);
  assert.equal(hang?(error as Error).message:"401",hang?"ACADEMY_AUTHORITY_TIMEOUT":String((error as AcademyAccessError).status));
  stop();
 }
});

test("a late entitlement read cannot replace another enrollment or a backgrounded screen",async()=>{
 const active={id:"e1",version_id:"v1",state:"ACTIVE",access_state:"ACTIVE"};
 let complete!:(value:{enrollments:typeof active[]})=>void;
 let signal:AbortSignal|undefined,verified=0,lost=0,current=true;
 const stop=watchAcademyEnrollment(active,s=>{
  signal=s;return new Promise<{enrollments:typeof active[]}>(resolve=>{complete=resolve;});
 },()=>current,()=>{verified++},()=>{lost++},2,100);
 current=false;stop();complete({enrollments:[active]});
 await new Promise(resolve=>setTimeout(resolve,10));
 assert.equal(verified,0);assert.equal(lost,0);assert.equal(signal?.aborted,true);
});

import {academyAuthorOutlineIsValid,watchAcademyAuthorOutline} from "../../../packages/contracts/src/academy-access.ts";

test("author preview closes for another version, state, lesson body, or malformed outline",async()=>{
 const original={version_id:"v1",state:"DRAFT",modules:[{id:"m1"}],lessons:[{id:"l1",body:"private"}]};
 assert.equal(academyAuthorOutlineIsValid("v1",original),true);
 assert.equal(academyAuthorOutlineIsValid("v2",original),false);
 for(const changed of [{...original,version_id:"v2"},{...original,state:"PUBLISHED"},{...original,lessons:[{id:"l1",body:"replacement"}]},{...original,modules:null}]){
  let reads=0,finish!:(error:unknown)=>void;
  const denied=new Promise(resolve=>{finish=resolve;});
  const stop=watchAcademyAuthorOutline(original,async()=>++reads===1?original:changed as typeof original,()=>true,finish,2,50);
  assert.equal((await denied as Error).message,"ACADEMY_AUTHOR_PREVIEW_CHANGED");
  assert.equal(reads,2);stop();
 }
});

test("author preview does not accept a deadline failure, expired session or stale response",async()=>{
 const original={version_id:"v1",state:"DRAFT",modules:[],lessons:[]};
 for(const hang of [false,true]){
  let signal:AbortSignal|undefined,finish!:(error:unknown)=>void;
  const denied=new Promise(resolve=>{finish=resolve;});
  const stop=watchAcademyAuthorOutline(original,async s=>{
   signal=s;if(hang)return new Promise<never>(()=>{});
   throw new AcademyAccessError(401,"CLIENT_SESSION_REQUIRED");
  },()=>true,finish,2,10);
  const error=await denied;
  assert.equal(signal?.aborted,true);
  assert.equal(hang?(error as Error).message:String((error as AcademyAccessError).status),hang?"ACADEMY_AUTHORITY_TIMEOUT":"401");
  stop();
 }
 let current=true,lost=0,signal:AbortSignal|undefined,complete!:(value:typeof original)=>void;
 const stop=watchAcademyAuthorOutline(original,s=>{signal=s;return new Promise(resolve=>{complete=resolve;});},()=>current,()=>{lost++;},2,100);
 current=false;stop();complete({...original,version_id:"v2"});
 await new Promise(resolve=>setTimeout(resolve,10));
 assert.equal(lost,0);assert.equal(signal?.aborted,true);
});
