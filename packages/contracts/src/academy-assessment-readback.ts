import {academyAuthorityRejected} from "./academy-access.ts";
export type AssessmentAttempt={id:string;enrollment_id:string;lesson_id:string;attempt_no:number;result:"PENDING"|"PASSED"|"FAILED";score?:number;submitted_at:string;evaluated_at?:string};
export type AssessmentAppeal={id:string;attempt_id:string;state:string;reason:string;submitted_at:string};
export type AssessmentSnapshot={identity_id:string;enrollment_id:string;lesson_id:string;can_submit:boolean;next_attempt_no?:number;attempts:AssessmentAttempt[];appeals:AssessmentAppeal[]};
export type AssessmentIntent={owner:string;enrollment:string;lesson:string;expected_attempt_no:number;response:string};
export type AssessmentRequest=(path:string,body:unknown|undefined,owner:string)=>Promise<unknown>;
const uuid=(value:unknown):value is string=>typeof value==="string"&&/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value);
export const assessmentPath=(enrollment:string,lesson:string)=>`/v1/academy/enrollments/${encodeURIComponent(enrollment)}/assessments/${encodeURIComponent(lesson)}/attempts`;
export function requireAssessmentSnapshot(value:unknown,owner:string,enrollment:string,lesson:string):AssessmentSnapshot{
 const v=value as AssessmentSnapshot;
 if(!uuid(owner)||!uuid(enrollment)||!uuid(lesson)||!v||v.identity_id!==owner||v.enrollment_id!==enrollment||v.lesson_id!==lesson||
  !Array.isArray(v.attempts)||v.attempts.length>100||!Array.isArray(v.appeals)||v.appeals.length>v.attempts.length||
  v.attempts.some((a,i)=>!a||!uuid(a.id)||a.enrollment_id!==enrollment||a.lesson_id!==lesson||a.attempt_no!==i+1||!["PENDING","PASSED","FAILED"].includes(a.result)||
   typeof a.submitted_at!=="string"||("response_text" in a)||("evidence_ref" in a))||
  new Set(v.attempts.map(a=>a.id)).size!==v.attempts.length||typeof v.can_submit!=="boolean"||
  (v.can_submit?(v.next_attempt_no!==v.attempts.length+1||v.attempts.length>=100||v.attempts.some(a=>a.result!=="FAILED")):v.next_attempt_no!==undefined)||
  v.appeals.some(a=>!a||!uuid(a.id)||!v.attempts.some(t=>t.id===a.attempt_id&&t.result!=="PENDING")||typeof a.reason!=="string"||typeof a.state!=="string")||
  new Set(v.appeals.map(a=>a.attempt_id)).size!==v.appeals.length)throw Object.assign(Error("Точная история задания не подтверждена."),{status:403});
 return v;
}
export async function readAssessment(request:AssessmentRequest,owner:string,enrollment:string,lesson:string){
 return requireAssessmentSnapshot(await request(assessmentPath(enrollment,lesson),undefined,owner),owner,enrollment,lesson);
}
export function createAssessmentIntent(snapshot:AssessmentSnapshot,answer:string):AssessmentIntent{
 const response=answer.trim();
 if(!response||!snapshot.can_submit||snapshot.next_attempt_no!==snapshot.attempts.length+1||snapshot.attempts.length>=100||snapshot.attempts.some(a=>a.result!=="FAILED"))throw Error("Новая попытка пока недоступна.");
 return {owner:snapshot.identity_id,enrollment:snapshot.enrollment_id,lesson:snapshot.lesson_id,expected_attempt_no:snapshot.attempts.length+1,response};
}
// No request can switch ordinal, body or owner during recovery. The server
// matches the stored original body before returning the existing receipt.
export async function confirmAssessment(request:AssessmentRequest,intent:AssessmentIntent){
 const receipt=await request(assessmentPath(intent.enrollment,intent.lesson),{response:intent.response,expected_attempt_no:intent.expected_attempt_no},intent.owner) as AssessmentAttempt;
 if(!receipt||!uuid(receipt.id)||receipt.enrollment_id!==intent.enrollment||receipt.lesson_id!==intent.lesson||receipt.attempt_no!==intent.expected_attempt_no)throw Error("Попытка ещё не подтверждена.");
 const snapshot=await readAssessment(request,intent.owner,intent.enrollment,intent.lesson);
 const confirmed=snapshot.attempts.find(a=>a.id===receipt.id&&a.attempt_no===intent.expected_attempt_no);
 if(!confirmed)throw Error("Попытка ещё не подтверждена.");
 return {snapshot,confirmed};
}
export async function confirmAssessmentAppeal(request:AssessmentRequest,snapshot:AssessmentSnapshot,attemptID:string,reason:string){
 const trimmed=reason.trim();
 if(!snapshot.attempts.some(a=>a.id===attemptID&&a.result!=="PENDING")||trimmed.length<10)throw Error("Проверьте основание апелляции.");
 let failure:unknown;
 try{await request(`/v1/academy/attempts/${encodeURIComponent(attemptID)}/appeals`,{reason:trimmed},snapshot.identity_id)}catch(error){if(academyAuthorityRejected(error,true))throw error;failure=error}
 const latest=await readAssessment(request,snapshot.identity_id,snapshot.enrollment_id,snapshot.lesson_id);
 const confirmed=latest.appeals.find(a=>a.attempt_id===attemptID&&a.reason===trimmed);
 if(!confirmed)throw failure??Error("Апелляция ещё не подтверждена.");
 return {snapshot:latest,confirmed};
}

// A definitive conflict is not proof of the submitted body. The caller must
// explicitly request current history before letting go of the pending intent.
// Only a canonical occupied ordinal permits clearing that intent; this never
// submits, increments, or claims the conflicting response belongs to it.
export async function reconcileAssessmentConflict(request:AssessmentRequest,intent:AssessmentIntent){
 const snapshot=await readAssessment(request,intent.owner,intent.enrollment,intent.lesson);
 const occupied=snapshot.attempts.find(a=>a.attempt_no===intent.expected_attempt_no);
 return {snapshot,occupied};
}
