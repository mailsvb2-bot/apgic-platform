export const academyLearningHistoryPath="/v1/academy/me/history/export";
export const academyLearningHistoryPage="/academy/history/export";
export const academyLearningHistoryMaxBytes=16*1024*1024;
const uuid=/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i;
const time=(v:unknown):v is string=>typeof v==="string"&&Number.isFinite(Date.parse(v));
const object=(value:unknown):Record<string,unknown>=>{if(!value||typeof value!=="object"||Array.isArray(value))throw Error("ACADEMY_HISTORY_EXPORT_INVALID");return value as Record<string,unknown>};
const keys=(value:Record<string,unknown>,allowed:string[])=>Object.keys(value).every(key=>allowed.includes(key));
const id=(value:unknown):value is string=>typeof value==="string"&&uuid.test(value);
const text=(value:unknown)=>typeof value==="string"&&value.trim().length>0;
const integer=(value:unknown,minimum=1):value is number=>typeof value==="number"&&Number.isSafeInteger(value)&&value>=minimum;
export function requireAcademyLearningHistory(value:unknown,expectedIdentity:string):void{
 const p=object(value);
 if(!keys(p,["schema_version","identity_id","generated_at","complete","enrollments"])||p.schema_version!=="academy-learning-export-v1"||p.identity_id!==expectedIdentity||!id(p.identity_id)||!time(p.generated_at)||p.complete!==true||!Array.isArray(p.enrollments)||p.enrollments.length>1000)throw Error("ACADEMY_HISTORY_EXPORT_INVALID");
 const seenEnrollment=new Set<string>(),seenAttempt=new Set<string>();let count=0;
 for(const row of p.enrollments){
  const r=object(row),e=object(r.enrollment);
  if(!keys(r,["enrollment","attempts"])||!keys(e,["id","course_id","course_title","version_no","version_id","access_state","state","enrolled_at","completed_at"])||!id(e.id)||seenEnrollment.has(e.id)||!id(e.course_id)||!id(e.version_id)||!text(e.course_title)||!integer(e.version_no)||!["ACTIVE","REVOKED"].includes(String(e.access_state))||!["ACTIVE","COMPLETED","REVOKED"].includes(String(e.state))||!time(e.enrolled_at)||e.state==="REVOKED"&&e.access_state!=="REVOKED"||(e.state==="COMPLETED"?!time(e.completed_at):e.completed_at!==undefined)||!Array.isArray(r.attempts))throw Error("ACADEMY_HISTORY_EXPORT_INVALID");
  seenEnrollment.add(e.id);
  for(const entry of r.attempts){
   const a=object(entry);count++;
   if(count>20000||!keys(a,["id","enrollment_id","lesson_id","attempt_no","result","score","rubric_version","submitted_at","evaluated_at"])||!id(a.id)||seenAttempt.has(a.id)||a.enrollment_id!==e.id||!id(a.lesson_id)||!integer(a.attempt_no)||!text(a.rubric_version)||!time(a.submitted_at)||!["PENDING","PASSED","FAILED"].includes(String(a.result))||(a.result==="PENDING"?(a.score!==undefined||a.evaluated_at!==undefined):(!integer(a.score,0)||a.score>100||!time(a.evaluated_at))))throw Error("ACADEMY_HISTORY_EXPORT_INVALID");
   seenAttempt.add(a.id);
  }
 }
}
// Do not trust Content-Length alone. Stop reading if a response exceeds the
// exact full-export byte ceiling and never produce a partial file.
export async function readAcademyHistoryText(response:Response,expectedIdentity:string,current:()=>boolean):Promise<string>{
 if(!current()||!response.ok||!response.headers.get("content-type")?.toLowerCase().startsWith("application/json")||!response.body)throw Error("ACADEMY_HISTORY_EXPORT_UNAVAILABLE");
 const reader=response.body.getReader(),decoder=new TextDecoder("utf-8",{fatal:true});let size=0,raw="";
 try{while(true){if(!current())throw Error("ACADEMY_HISTORY_EXPORT_SESSION_CHANGED");const {done,value}=await reader.read();if(done)break;size+=value.byteLength;if(size>academyLearningHistoryMaxBytes)throw Error("ACADEMY_HISTORY_EXPORT_TOO_LARGE");raw+=decoder.decode(value,{stream:true});}raw+=decoder.decode();}
 catch(error){await reader.cancel().catch(()=>{});throw error;}finally{reader.releaseLock();}
 if(!current())throw Error("ACADEMY_HISTORY_EXPORT_SESSION_CHANGED");let parsed:unknown;try{parsed=JSON.parse(raw);}catch{throw Error("ACADEMY_HISTORY_EXPORT_INVALID");}requireAcademyLearningHistory(parsed,expectedIdentity);return raw;
}
