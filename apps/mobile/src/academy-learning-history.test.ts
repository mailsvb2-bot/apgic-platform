import {test} from "node:test";
import assert from "node:assert/strict";
import {academyLearningHistoryMaxBytes,requireAcademyLearningHistory,readAcademyHistoryText} from "../../../packages/contracts/src/academy-learning-history.ts";
import {openNativeAcademyHistoryExport} from "./native-academy-history-export.ts";
const owner="00000000-0000-4000-8000-000000000001",other="00000000-0000-4000-8000-000000000002",en="00000000-0000-4000-8000-000000000003",attempt="00000000-0000-4000-8000-000000000004",time="2027-01-01T10:00:00Z";
const enrollment={id:en,course_id:other,version_no:1,version_id:en,course_title:"Synthetic course",access_state:"REVOKED",state:"COMPLETED",enrolled_at:time,completed_at:time};
const result={id:attempt,enrollment_id:en,lesson_id:other,attempt_no:1,result:"FAILED",score:30,rubric_version:"synthetic",submitted_at:time,evaluated_at:time};
const history={schema_version:"academy-learning-export-v1",identity_id:owner,complete:true,generated_at:time,enrollments:[{enrollment,attempts:[result]}]};
const personal=(id=owner)=>({identity_id:id,as_of:time,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]});
test("complete export is exact owner, historical revoked access, and excludes raw responses",async()=>{
 requireAcademyLearningHistory(history,owner);
 for(const row of [{...history,identity_id:other},{...history,complete:false},{...history,enrollments:[{enrollment,attempts:[{...result,response_text:"private"}]}]},{...history,enrollments:[{enrollment,attempts:[{...result,enrollment_id:other}]}]},{...history,enrollments:[{enrollment,attempts:[result,result]}]}])assert.throws(()=>requireAcademyLearningHistory(row,owner));
 assert.equal(await readAcademyHistoryText(Response.json(history),owner,()=>true),JSON.stringify(history));
 await assert.rejects(readAcademyHistoryText(Response.json(history),owner,()=>false));
 const oversized=new ReadableStream<Uint8Array>({start(controller){controller.enqueue(new Uint8Array(academyLearningHistoryMaxBytes+1));controller.close();}});
 await assert.rejects(readAcademyHistoryText(new Response(oversized,{headers:{"Content-Type":"application/json"}}),owner,()=>true),/TOO_LARGE/);
});
test("native export browser handoff sends only canonical page and stops on account switch",async()=>{
 for(const mode of ["success","switch","cancel","denied"]){let calls=0,opens=0,current=true;
  const promise=openNativeAcademyHistoryExport({baseURL:"https://api.invalid",sessionCookie:"synthetic=one"},()=>current,async uri=>{assert.equal(uri,"https://apgic.ru/academy/history/export");opens++},async(url,init)=>{
   assert.equal(new URL(String(url)).pathname,"/v1/client/personal");assert.equal(new Headers(init?.headers).get("Cookie"),"synthetic=one");assert.equal(init?.redirect,"error");calls++;
   if(mode==="cancel")current=false;
   return Response.json(personal(mode==="switch"&&calls===2?other:owner),{status:mode==="denied"?403:200});
  });
  if(mode==="success"){assert.equal(await promise,true);assert.equal(opens,1);assert.equal(calls,2);}else{await assert.rejects(promise);assert.equal(opens,0);}
 }
});
