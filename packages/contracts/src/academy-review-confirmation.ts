import {academyReviewPath,academyReviewReceiptMatches,type AcademyReviewAttempt,type AcademyReviewDecision} from "./academy-access.ts";
import {readEducationalOutcomes,type EducationalOutcome} from "./academy-educational-outcomes.ts";

const uuid=(value:unknown):value is string=>typeof value==="string"&&/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value);
const timestamp=(value:unknown):value is string=>typeof value==="string"&&Number.isFinite(Date.parse(value));
export const reviewQueuePath="/v1/academy/review/attempts";
export function academyReviewQueuePagePath(after="",selected=""):string{
 if((after&&!uuid(after))||(selected&&!uuid(selected))||(after&&selected))throw Error("ACADEMY_REVIEW_QUEUE_INVALID");
 return reviewQueuePath+(after?"?after="+encodeURIComponent(after):selected?"?selected="+encodeURIComponent(selected):"");
}
export type AcademyReviewQueue={identity_id?:string;attempts:AcademyReviewAttempt[];next_cursor?:string};
// Older empty queues may remain empty; never show an unbound private answer
// or allow a grading mutation from an unbound legacy response.
export function requireAcademyReviewQueue(value:unknown,expected?:string,after="",selected=""):AcademyReviewQueue{
 const p=value as AcademyReviewQueue|null;
 if(!p||!Array.isArray(p.attempts)||p.attempts.length>100)throw Error("ACADEMY_REVIEW_QUEUE_INVALID");
 if(p.identity_id===undefined&&p.attempts.length===0&&!expected&&!after&&!selected&&p.next_cursor===undefined)return {attempts:[]};
 if(!uuid(p.identity_id)||expected!==undefined&&p.identity_id!==expected)throw Object.assign(Error("Сессия автора изменена."),{status:403});
 if(p.attempts.some(r=>!r||!uuid(r.attempt_id)||!uuid(r.enrollment_id)||!uuid(r.lesson_id)||!Number.isInteger(r.attempt_no)||r.attempt_no<1||!Number.isInteger(r.passing_score)||r.passing_score<0||r.passing_score>100||typeof r.response_text!=="string"||typeof r.rubric_version!=="string"||!r.rubric_version||typeof r.course_title!=="string"||typeof r.lesson_title!=="string"||!timestamp(r.submitted_at))||new Set(p.attempts.map(r=>r.attempt_id)).size!==p.attempts.length)throw Error("ACADEMY_REVIEW_QUEUE_INVALID");
 if(p.attempts.some(r=>r.attempt_id===after)||p.next_cursor!==undefined&&(!uuid(p.next_cursor)||p.attempts.length!==100||p.attempts.at(-1)?.attempt_id!==p.next_cursor)||selected&&(p.attempts.length!==1||p.attempts[0].attempt_id!==selected||p.next_cursor!==undefined))throw Error("ACADEMY_REVIEW_QUEUE_INVALID");
 return p;
}
export type AcademyGradeRequest=(path:string,body:unknown|undefined,owner:string|undefined,signal:AbortSignal)=>Promise<unknown>;
const currentOrThrow=(current:()=>boolean)=>{if(!current())throw Error("ACADEMY_REVIEW_CONTEXT_CHANGED");};
function matchesDecision(row:AcademyReviewAttempt,decision:AcademyReviewDecision):boolean{
 const a=decision.attempt;return row.attempt_id===a.attempt_id&&row.enrollment_id===a.enrollment_id&&row.lesson_id===a.lesson_id&&row.attempt_no===a.attempt_no&&row.rubric_version===a.rubric_version&&row.passing_score===a.passing_score;
}
function matchesEvidence(row:EducationalOutcome,decision:AcademyReviewDecision):boolean{
 const {attempt,input}=decision,grade=input.score>=attempt.passing_score?"PASSED":"FAILED";
 return row.id===attempt.attempt_id&&row.attempt_id===attempt.attempt_id&&row.attempt_no===attempt.attempt_no&&row.rubric_version===attempt.rubric_version&&row.original_score===input.score&&row.original_result===grade&&row.decision===grade&&row.evidence_ref===input.evidence_ref&&timestamp(row.decided_at);
}
// React Native engines may not implement AbortSignal.timeout. A separate
// bounded controller per request also leaves the recovery GET usable after a
// timed-out POST; a late response never restores a disposed view.
async function bounded<T>(operation:(signal:AbortSignal)=>Promise<T>,ms:number):Promise<T>{
 const controller=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 try{return await Promise.race([operation(controller.signal),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(Error("ACADEMY_REVIEW_TIMEOUT"));},ms);})]);}finally{if(timer!==undefined)clearTimeout(timer);}
}
const status=(error:unknown)=>(error as {status?:number}|null)?.status;
// Native and Web use this same bounded contract. The exact GRADE history is
// the existing author-owned receipt, including the original evidence_ref.
// A second POST is never used to reconcile an ambiguous response.
export async function confirmAcademyGrade(request:AcademyGradeRequest,decision:AcademyReviewDecision,owner:string,current:()=>boolean,readOnly=false):Promise<EducationalOutcome>{
 if(!uuid(owner)||!uuid(decision.attempt.attempt_id)||!uuid(decision.attempt.enrollment_id)||!uuid(decision.attempt.lesson_id))throw Error("ACADEMY_REVIEW_QUEUE_INVALID");
 currentOrThrow(current);
 const readback=async()=>{
  currentOrThrow(current);
  let page;
  try{page=await bounded(signal=>readEducationalOutcomes(async(path,expected,readSignal)=>{const value=await request(path,undefined,expected,readSignal);if((value as {identity_id?:string}|null)?.identity_id!==owner)throw Object.assign(Error("Сессия автора изменена."),{status:403});return value;},"GRADE",owner,"",decision.attempt.attempt_id,signal),10000);}catch(error){
   currentOrThrow(current);if(status(error)===401||status(error)===403)throw error;
   throw Error("Оценка пока не подтверждена. Проверьте то же решение только чтением.");
  }
  currentOrThrow(current);
  const row=page.items[0];if(!matchesEvidence(row,decision))throw Object.assign(Error("Сервер уже сохранил другое решение. Проверьте историю оценок."),{status:409});
  return row;
 };
 if(readOnly)return readback();
 let queue:AcademyReviewQueue;
 try{queue=requireAcademyReviewQueue(await bounded(signal=>request(academyReviewQueuePagePath("",decision.attempt.attempt_id),undefined,owner,signal),10000),owner,"",decision.attempt.attempt_id);}
 catch(error){currentOrThrow(current);if(status(error)===404)return readback();throw error;}
 currentOrThrow(current);
 const item=queue.attempts.find(r=>r.attempt_id===decision.attempt.attempt_id);
 if(!item)return readback();
 if(!matchesDecision(item,decision))throw Object.assign(Error("Работа изменилась. Выберите актуальную работу заново."),{status:409});
 try{
  const receipt=await bounded(signal=>request(academyReviewPath(decision)+"/confirmed-owner",decision.input,owner,signal),15000);
  currentOrThrow(current);if(!academyReviewReceiptMatches(decision,receipt))throw Error("ACADEMY_REVIEW_UNCONFIRMED");
 }catch(error){
  currentOrThrow(current);const code=status(error);
  if(code===400||code===401||code===402||code===403||code===404||code===422)throw error;
 }
 return readback();
}
