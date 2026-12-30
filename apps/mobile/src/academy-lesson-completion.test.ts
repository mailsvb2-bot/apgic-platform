import {test} from "node:test";
import assert from "node:assert/strict";
import {academyConfirmedLessonPath,confirmAcademyLesson} from "../../../packages/contracts/src/academy-lesson-completion.ts";
const owner="11111111-1111-4111-8111-111111111111",other="22222222-2222-4222-8222-222222222222",id="33333333-3333-4333-8333-333333333333",version_id="44444444-4444-4444-8444-444444444444",lesson="55555555-5555-4555-8555-555555555555";
const enrollment={id,version_id,state:"ACTIVE",access_state:"ACTIVE"};
const projection=(done:boolean,kind:"READING"|"VIDEO"="READING")=>({owner,enrolled:enrollment,lessons:[{id:lesson,kind,available:true,...(done?{completed:true}:{})}],progress:done?{action:"COMPLETE_COURSE" as const,total:1,completed:1}:{action:"CONTINUE_LESSON" as const,total:1,completed:0,next_lesson_id:lesson}});
test("lesson confirmation uses original owner, exact current progress and one write; no duplicate after lost ACK",async()=>{
 let done=false,writes=0,reads=0;
 const read=async()=>{reads++;return projection(done)};
 const result=await confirmAcademyLesson(owner,enrollment,{id:lesson,kind:"READING"},()=>true,read,async(path,expected)=>{
  writes++;assert.equal(path,academyConfirmedLessonPath(id,lesson));assert.equal(expected,owner);done=true;throw Error("lost ACK");
 });
 assert.equal(result?.confirmed,true);assert.equal(result?.acknowledged,false);assert.equal(writes,1);assert.equal(reads,2);
 const replay=await confirmAcademyLesson(owner,enrollment,{id:lesson,kind:"READING"},()=>true,read,async()=>assert.fail("no second mutation"));
 assert.equal(replay?.confirmed,true);assert.equal(replay?.attempted,false);
});
test("video not delivered, wrong or missing receipt and stale progress never create a completed projection",async()=>{
 for(const mode of ["denied","stale","missing"]){
  const result=await confirmAcademyLesson(owner,enrollment,{id:lesson,kind:"VIDEO"},()=>true,async()=>projection(false,"VIDEO"),async()=>{
   if(mode==="denied")throw Object.assign(Error("not delivered"),{status:403});return mode==="stale"?{state:"COMPLETED"}:{};
  });
  assert.equal(result?.confirmed,false);assert.equal(result?.projection.lessons[0].completed,undefined);
 }
 let reads=0;
 const mismatch=await confirmAcademyLesson(owner,enrollment,{id:lesson,kind:"READING"},()=>true,async()=>++reads===1?projection(false):{...projection(true),progress:projection(false).progress},async()=>({state:"COMPLETED"}));
 assert.equal(mismatch?.confirmed,false);
});
test("changed owner or lesson cannot write; navigation and 401 never revive closed learning",async()=>{
 for(const data of [{...projection(false),owner:other},{...projection(false),enrolled:{...enrollment,version_id:other}},{...projection(false),lessons:[{...projection(false).lessons[0],id:other}]}]){
  await assert.rejects(confirmAcademyLesson(owner,enrollment,{id:lesson,kind:"READING"},()=>true,async()=>data,async()=>assert.fail("stale selection mutation")));
 }
 let live=true,reads=0;
 const result=await confirmAcademyLesson(owner,enrollment,{id:lesson,kind:"READING"},()=>live,async()=>{reads++;return projection(false)},async()=>{live=false;return {state:"COMPLETED"}});
 assert.equal(result,null);assert.equal(reads,1);
 await assert.rejects(confirmAcademyLesson(owner,enrollment,{id:lesson,kind:"READING"},()=>true,async()=>projection(false),async()=>{throw Object.assign(Error("signed session lost"),{status:401})}),/signed session lost/);
});
