import test from "node:test";
import assert from "node:assert/strict";
import {curriculumIntent,curriculumPath,confirmCurriculum} from "../../../packages/contracts/src/academy-curriculum-request.ts";
const owner="11111111-1111-4111-8111-111111111111",course="22222222-2222-4222-8222-222222222222",version="33333333-3333-4333-8333-333333333333",key="44444444-4444-4444-8444-444444444444",module="55555555-5555-4555-8555-555555555555",lesson="66666666-6666-4666-8666-666666666666";
const intent=curriculumIntent(owner,course,version,module,key,{title:" Assessment ",ordinal:2,kind:"ASSESSMENT",passing_score:80,rubric_version:"human-review-v1"});
const item={id:lesson,module_id:module,...intent.input};
const receipt={identity_id:owner,request_id:key,course_id:course,version_id:version,item};
test("lost committed curriculum acknowledgement recovers by exactly one signed read, never another write",async()=>{
 let posts=0,reads=0;
 const x=await confirmCurriculum(intent,async(path,body,headers)=>{assert.equal(headers["X-Academy-Identity"],owner);assert.equal(headers["Idempotency-Key"],key);if(body){posts++;assert.equal(path,curriculumPath(intent));throw Error("transport lost");}reads++;assert.equal(path,curriculumPath(intent,true));return receipt;},()=>true);
 assert.equal(x?.id,lesson);assert.equal(posts,1);assert.equal(reads,1);
});
test("manual curriculum recovery stays read-only and rejects changed identity or input",async()=>{
 await assert.rejects(confirmCurriculum(intent,async(_path,body)=>{assert.equal(body,undefined);return {...receipt,identity_id:module};},()=>true,true),/Сессия автора/);
 await assert.rejects(confirmCurriculum(intent,async(_path,body)=>{assert.equal(body,undefined);return {...receipt,item:{...item,passing_score:81}};},()=>true,true),/не подтверждено/);
 let current=true;assert.equal(await confirmCurriculum(intent,async()=>{current=false;return item;},()=>current),null);
});
