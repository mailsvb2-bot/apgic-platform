import {parseClientPersonalView} from "./client-personal.ts";
export const academyPreferencePath="/v1/academy/me/notifications";
export const academyLearningNoticePath="/v1/academy/me/learning-notices";
export type AcademyNoticePreferences={enabled:boolean;learning_updates:boolean;assessment_results:boolean;certificate_updates:boolean};
export const academyPreferenceLabels={enabled:"Разрешить уведомления",learning_updates:"События обучения",assessment_results:"Результаты проверки",certificate_updates:"Сертификаты"};
export const academyLearningNoticeLabels={ACADEMY_LEARNER_ENROLLED:"Зачисление на курс подтверждено",ACADEMY_LESSON_COMPLETED:"Завершение урока зафиксировано",ACADEMY_LEARNING_COMPLETED:"Завершение курса зафиксировано",ACADEMY_ASSESSMENT_REVIEWED:"Работа проверена",ACADEMY_CERTIFICATE_ISSUED:"Сертификат обучения выдан",ACADEMY_CERTIFICATE_REVOKED:"Сертификат обучения отозван"} as const;
export type AcademyLearningNotice={id:string;purpose:keyof typeof academyLearningNoticeLabels;enrollment_id:string;course_title:string;created_at:string;state:"TRANSPORT_NOT_CONFIGURED"};
export type AcademyLearningNoticePage={identity_id:string;observed_at:string;enabled:boolean;items:AcademyLearningNotice[];next_cursor?:string};
const uuid=/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i;
const id=(value:unknown):value is string=>typeof value==="string"&&uuid.test(value);
const time=(value:unknown):value is string=>typeof value==="string"&&Number.isFinite(Date.parse(value));
function record(value:unknown):Record<string,unknown>{if(!value||typeof value!=="object"||Array.isArray(value))throw Error("ACADEMY_NOTICE_INVALID");return value as Record<string,unknown>}
const allowed=(value:Record<string,unknown>,keys:string[])=>Object.keys(value).every(key=>keys.includes(key));
export function requireAcademyNoticePreferences(value:unknown):AcademyNoticePreferences{
 const p=record(value);if(!allowed(p,Object.keys(academyPreferenceLabels))||Object.keys(academyPreferenceLabels).some(k=>typeof p[k]!=="boolean")||!p.enabled&&(p.learning_updates||p.assessment_results||p.certificate_updates))throw Error("ACADEMY_NOTICE_INVALID");return p as AcademyNoticePreferences;
}
export function normalizeAcademyNoticePreferences(value:AcademyNoticePreferences):AcademyNoticePreferences{return value.enabled?requireAcademyNoticePreferences(value):{enabled:false,learning_updates:false,assessment_results:false,certificate_updates:false};}
export function requireAcademyLearningNoticePage(value:unknown,identity:string):AcademyLearningNoticePage{
 const p=record(value);if(!allowed(p,["identity_id","observed_at","enabled","items","next_cursor"])||p.identity_id!==identity||!id(p.identity_id)||!time(p.observed_at)||typeof p.enabled!=="boolean"||!Array.isArray(p.items)||p.items.length>50||!p.enabled&&p.items.length!==0)throw Error("ACADEMY_NOTICE_INVALID");
 const seen=new Set<string>();for(const raw of p.items){const n=record(raw);if(!allowed(n,["id","purpose","enrollment_id","course_title","created_at","state"])||!id(n.id)||seen.has(n.id)||!id(n.enrollment_id)||typeof n.purpose!=="string"||!Object.hasOwn(academyLearningNoticeLabels,n.purpose)||typeof n.course_title!=="string"||!n.course_title.trim()||!time(n.created_at)||Date.parse(n.created_at)>Date.parse(p.observed_at)||n.state!=="TRANSPORT_NOT_CONFIGURED")throw Error("ACADEMY_NOTICE_INVALID");seen.add(n.id);}
 if(p.next_cursor!==undefined&&(!id(p.next_cursor)||p.items.at(-1)?.id!==p.next_cursor))throw Error("ACADEMY_NOTICE_INVALID");return p as AcademyLearningNoticePage;
}
export type AcademyNoticeRequest=(path:string,init?:RequestInit)=>Promise<{ok:boolean;status:number;value:unknown}>;
const check=(r:{ok:boolean;status:number})=>{if(!r.ok)throw Error(r.status===401||r.status===403?"ACADEMY_NOTICE_SESSION_CHANGED":"ACADEMY_NOTICE_UNAVAILABLE")};
async function owner(request:AcademyNoticeRequest,expected?:string):Promise<string>{const r=await request("/v1/client/personal");check(r);const value=parseClientPersonalView(r.value).identity_id;if(expected&&expected!==value)throw Error("ACADEMY_NOTICE_SESSION_CHANGED");return value;}
export async function readAcademyNoticePreferences(request:AcademyNoticeRequest,expected?:string){
 const identity=await owner(request,expected);const r=await request(academyPreferencePath,{headers:{"X-Academy-Notification-Identity":identity}});check(r);const preferences=requireAcademyNoticePreferences(r.value);await owner(request,identity);return {identity,preferences};
}
export async function saveAcademyNoticePreferences(request:AcademyNoticeRequest,expected:string,draft:AcademyNoticePreferences){
 if(!id(expected))throw Error("ACADEMY_NOTICE_SESSION_CHANGED");const identity=await owner(request,expected),desired=normalizeAcademyNoticePreferences(draft);
 // Exactly one explicit write; unknown acknowledgement is recovered by the
 // canonical read only, never by repeating an opt-in mutation.
 try{const r=await request(academyPreferencePath,{method:"POST",headers:{"X-Academy-Notification-Identity":identity,"Content-Type":"application/json"},body:JSON.stringify(desired)});if(r.status===401||r.status===403)check(r);}catch(error){if(error instanceof Error&&error.message==="ACADEMY_NOTICE_SESSION_CHANGED")throw error;}
 const readback=await readAcademyNoticePreferences(request,identity);if(Object.keys(desired).some(k=>desired[k as keyof AcademyNoticePreferences]!==readback.preferences[k as keyof AcademyNoticePreferences]))throw Error("ACADEMY_NOTICE_SAVE_UNCONFIRMED");return readback;
}
class AcademyLearningNoticeHistoryUnavailable extends Error{constructor(){super("ACADEMY_NOTICE_UNAVAILABLE");}}
async function readAcademyLearningNoticeSnapshot(request:AcademyNoticeRequest,cursor="",expected?:string){
 if(cursor&&!id(cursor))throw Error("ACADEMY_NOTICE_INVALID");const identity=await owner(request,expected);const r=await request(academyLearningNoticePath+"?limit=20"+(cursor?"&cursor="+encodeURIComponent(cursor):""),{headers:{"X-Academy-Notification-Identity":identity}});if(r.status===503)throw new AcademyLearningNoticeHistoryUnavailable();check(r);const page=requireAcademyLearningNoticePage(r.value,identity);
 const {preferences}=await readAcademyNoticePreferences(request,identity);
 const category=(purpose:AcademyLearningNotice["purpose"])=>purpose==="ACADEMY_ASSESSMENT_REVIEWED"?preferences.assessment_results:purpose==="ACADEMY_CERTIFICATE_ISSUED"||purpose==="ACADEMY_CERTIFICATE_REVOKED"?preferences.certificate_updates:preferences.learning_updates;
 if(page.enabled!==preferences.enabled||page.items.some(item=>!preferences.enabled||!category(item.purpose)))throw Error("ACADEMY_NOTICE_PREFERENCE_CHANGED");return {page,preferences};
}
export async function readAcademyLearningNoticePage(request:AcademyNoticeRequest,cursor="",expected?:string){
 return (await readAcademyLearningNoticeSnapshot(request,cursor,expected)).page;
}
// The optional history projection is not part of the confirmed preference write.
// Only a temporary 503 at the history endpoint is recoverable here, and only
// after freshly reconfirming the same owner and the exact saved preferences.
export async function refreshAcademyLearningNoticePageAfterPreferenceSave(request:AcademyNoticeRequest,receipt:{identity:string;preferences:AcademyNoticePreferences}):Promise<AcademyLearningNoticePage|null>{
 let page:AcademyLearningNoticePage|null=null,preferences:AcademyNoticePreferences;
 try{const snapshot=await readAcademyLearningNoticeSnapshot(request,"",receipt.identity);page=snapshot.page;preferences=snapshot.preferences;}
 catch(error){if(!(error instanceof AcademyLearningNoticeHistoryUnavailable))throw error;preferences=(await readAcademyNoticePreferences(request,receipt.identity)).preferences;}
 if(Object.keys(academyPreferenceLabels).some(k=>receipt.preferences[k as keyof AcademyNoticePreferences]!==preferences[k as keyof AcademyNoticePreferences]))throw Error("ACADEMY_NOTICE_PREFERENCE_CHANGED");
 return page;
}
