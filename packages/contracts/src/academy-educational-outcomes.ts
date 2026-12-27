export type OutcomeKind="GRADE"|"APPEAL";
export type EducationalOutcome={id:string;attempt_id:string;course_title:string;lesson_title:string;attempt_no:number;rubric_version:string;original_result:"FAILED"|"PASSED";original_score:number;decision:"FAILED"|"PASSED"|"UPHELD"|"REJECTED";decided_at:string;evidence_ref?:string};
export type EducationalOutcomePage={identity_id:string;kind:OutcomeKind;items:EducationalOutcome[];next_cursor?:string};
export type OutcomeRequest=(path:string,owner:string|undefined,signal:AbortSignal)=>Promise<unknown>;
const uuid=(value:unknown):value is string=>typeof value==="string"&&/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value);
export function educationalOutcomePath(kind:OutcomeKind,after="",selected=""){
 if(after&&selected||after&&!uuid(after)||selected&&!uuid(selected))throw Error("Некорректная история решений.");
 const q=new URLSearchParams({kind});if(after)q.set("after",after);if(selected)q.set("selected",selected);return "/v1/academy/review/history?"+q;
}
export function requireEducationalOutcomePage(value:unknown,kind:OutcomeKind,owner?:string,selected=""):EducationalOutcomePage{
 const v=value as EducationalOutcomePage;
 if(!v||!uuid(v.identity_id)||owner&&owner!==v.identity_id||v.kind!==kind||!Array.isArray(v.items)||v.items.length>10||
  v.items.some(i=>!i||!uuid(i.id)||!uuid(i.attempt_id)||typeof i.course_title!=="string"||typeof i.lesson_title!=="string"||typeof i.rubric_version!=="string"||
   !Number.isInteger(i.attempt_no)||i.attempt_no<1||!Number.isInteger(i.original_score)||i.original_score<0||i.original_score>100||
   !["FAILED","PASSED"].includes(i.original_result)||typeof i.decided_at!=="string"||
   (kind==="GRADE"?(i.decision!==i.original_result||i.id!==i.attempt_id):!["UPHELD","REJECTED"].includes(i.decision))||
   (selected?typeof i.evidence_ref!=="string":i.evidence_ref!==undefined)||"response_text" in i||"learner_identity_id" in i)||
  new Set(v.items.map(i=>i.id)).size!==v.items.length||
  (selected?(v.items.length!==1||v.items[0].id!==selected||v.next_cursor!==undefined):v.next_cursor!==undefined&&(!uuid(v.next_cursor)||v.items.length!==10||v.items.at(-1)?.id!==v.next_cursor)))throw Error("История решений не подтверждена.");
 return v;
}
export async function readEducationalOutcomes(request:OutcomeRequest,kind:OutcomeKind,owner:string|undefined,after="",selected="",signal:AbortSignal=AbortSignal.timeout(10000)){
 return requireEducationalOutcomePage(await request(educationalOutcomePath(kind,after,selected),owner,signal),kind,owner,selected);
}
// Keep the read surface fail-closed on current owner/grant revocation. A
// stopped generation cannot restore a previous private history.
export function watchEducationalOutcomes(read:(signal:AbortSignal)=>Promise<EducationalOutcomePage>,current:()=>boolean,update:(value:EducationalOutcomePage)=>void,failed:(error:unknown)=>void,interval=2000){
 let stopped=false,timer:ReturnType<typeof setTimeout>|undefined,controller:AbortController|undefined;
 const tick=async()=>{
  if(stopped||!current())return;controller=new AbortController();const timeout=setTimeout(()=>controller?.abort(),10000);
  try{const result=await read(controller.signal);if(!stopped&&current()){update(result);timer=setTimeout(tick,interval)}}
  catch(error){if(!stopped&&current())failed(error)}
  finally{clearTimeout(timeout)}
 };
 void tick();return()=>{stopped=true;if(timer)clearTimeout(timer);controller?.abort()};
}
export const educationalOutcomeLabel=(decision:EducationalOutcome["decision"])=>({FAILED:"Не зачтено",PASSED:"Зачтено",UPHELD:"Апелляция удовлетворена",REJECTED:"Апелляция отклонена"}[decision]);
