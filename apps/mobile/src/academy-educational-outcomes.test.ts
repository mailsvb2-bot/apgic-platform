import test from "node:test";
import assert from "node:assert/strict";
import {requireEducationalOutcomePage,educationalOutcomePath,readEducationalOutcomes,watchEducationalOutcomes,type EducationalOutcomePage,type EducationalOutcome} from "../../../packages/contracts/src/academy-educational-outcomes.ts";
import {createAssessmentIntent,reconcileAssessmentConflict,type AssessmentSnapshot} from "../../../packages/contracts/src/academy-assessment-readback.ts";
const ids=Array.from({length:6},(_,i)=>`00000000-0000-4000-8000-00000000000${i}`);
const [owner,attempt,appeal,foreign,enrollment,lesson]=ids;
const i:EducationalOutcome={id:attempt,attempt_id:attempt,course_title:"Course",lesson_title:"Lesson",attempt_no:1,rubric_version:"v1",original_result:"FAILED",original_score:40,decision:"FAILED",decided_at:"2026-01-01T00:00:00Z"};
const p:EducationalOutcomePage={identity_id:owner,kind:"GRADE",items:[i]};
test("exact immutable owner grade and independent appeal receipt boundaries",()=>{
 assert.equal(requireEducationalOutcomePage(p,"GRADE",owner).items[0].original_score,40);
 assert.throws(()=>requireEducationalOutcomePage(p,"GRADE",foreign));
 assert.throws(()=>requireEducationalOutcomePage(p,"GRADE",owner,attempt));
 assert.throws(()=>requireEducationalOutcomePage({...p,items:[{...i,evidence_ref:"private"}]},"GRADE",owner));
 assert.throws(()=>requireEducationalOutcomePage({...p,items:[{...i,response_text:"private"}]},"GRADE",owner));
 const exact={...p,kind:"APPEAL",items:[{...i,id:appeal,decision:"UPHELD",evidence_ref:"review/own"}]};
 assert.equal(requireEducationalOutcomePage(exact,"APPEAL",owner,appeal).items[0].original_result,"FAILED");
 assert.throws(()=>requireEducationalOutcomePage(exact,"APPEAL",owner,attempt));
 assert.throws(()=>educationalOutcomePath("GRADE",attempt,appeal));
});
test("owned cursor and expected identity propagate to exact request",async()=>{
 const result=await readEducationalOutcomes(async(path,expected)=>{assert.equal(path,"/v1/academy/review/history?kind=GRADE&selected="+attempt);assert.equal(expected,owner);return {...p,items:[{...i,evidence_ref:"review/own"}]}},"GRADE",owner,"",attempt);
 assert.equal(result.items[0].id,attempt);
});
test("current grant rejection stops history watcher; stale generation cannot disclose",async()=>{
 let updates=0,errors=0,calls=0,current=true;
 const stop=watchEducationalOutcomes(async()=>{calls++;if(calls===1)return p;throw Error("grant revoked");},()=>current,()=>updates++,()=>errors++,1);
 await new Promise(r=>setTimeout(r,30));stop();assert.equal(updates,1);assert.equal(errors,1);
 let resolve!:(value:EducationalOutcomePage)=>void;const stopLate=watchEducationalOutcomes(()=>new Promise(r=>{resolve=r}),()=>current,()=>updates++,()=>errors++);
 current=false;resolve(p);await new Promise(r=>setTimeout(r,1));stopLate();assert.equal(updates,1);
});
test("learner resolves occupied ordinal without submitting/incrementing",async()=>{
 const snapshot:AssessmentSnapshot={identity_id:owner,enrollment_id:enrollment,lesson_id:lesson,can_submit:true,next_attempt_no:1,attempts:[],appeals:[]};
 const intent=createAssessmentIntent(snapshot,"different draft");
 let calls=0;const actual={id:attempt,enrollment_id:enrollment,lesson_id:lesson,attempt_no:1,result:"FAILED" as const,submitted_at:"2026-01-01T00:00:00Z"};
 const result=await reconcileAssessmentConflict(async(_path,body,expected)=>{calls++;assert.equal(body,undefined);assert.equal(expected,owner);return {...snapshot,next_attempt_no:2,attempts:[actual]}},intent);
 assert.equal(calls,1);assert.equal(result.occupied?.id,attempt);assert.equal(intent.expected_attempt_no,1);
 const missing=await reconcileAssessmentConflict(async()=>snapshot,intent);assert.equal(missing.occupied,undefined);
});
