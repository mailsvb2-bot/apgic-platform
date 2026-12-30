import test from "node:test";
import assert from "node:assert/strict";
import {confirmAuthorLessonPolicy,policyValues,requireLessonPolicy,equalPolicyValues,type PolicyScope} from "../../../packages/contracts/src/academy-author-lesson-policy.ts";
const scope:PolicyScope={owner:"11111111-1111-4111-8111-111111111111",course:"22222222-2222-4222-8222-222222222222",version:"33333333-3333-4333-8333-333333333333",lesson:"44444444-4444-4444-8444-444444444444",kind:"ASSESSMENT"};
const saved={identity_id:scope.owner,course_id:scope.course,version_id:scope.version,lesson_id:scope.lesson,kind:scope.kind,state:"DRAFT",revision:"a".repeat(64),release_at:null,deadline_at:null,max_attempts:3,submission_deadline:null};
test("exact saved policy is bound to signed author, course, version and lesson",()=>{
 assert.equal(requireLessonPolicy(saved,scope).max_attempts,3);
 for(const wrong of [{...saved,identity_id:scope.lesson},{...saved,version_id:scope.lesson},{...saved,lesson_id:scope.version},{...saved,max_attempts:0},{...saved,revision:"fake"}])assert.throws(()=>requireLessonPolicy(wrong,scope));
 assert.equal(equalPolicyValues(saved,{...saved,max_attempts:4}),false);
});
test("lost ACK recovers exact policy via one POST and read-only retry; stale rejection never POSTs again",async()=>{
 const change={expected_revision:saved.revision,...policyValues(saved),max_attempts:5};
 let writes=0,reads=0,drop=true;
 const request=async(_path:string,body:unknown,owner:string)=>{assert.equal(owner,scope.owner);if(body){writes++;assert.deepEqual(body,change);throw Error("lost ACK");}reads++;if(drop){drop=false;throw Object.assign(Error("unavailable"),{status:503});}return {...saved,revision:"b".repeat(64),max_attempts:5};};
 await assert.rejects(confirmAuthorLessonPolicy(scope,change,request,()=>true));
 const restored=await confirmAuthorLessonPolicy(scope,change,request,()=>true,true);assert.equal(restored?.confirmed,true);assert.equal(writes,1);assert.equal(reads,2);
 let conflicts=0;await assert.rejects(confirmAuthorLessonPolicy(scope,change,async()=>{conflicts++;throw Object.assign(Error("stale"),{status:409});},()=>true));assert.equal(conflicts,1);
});
