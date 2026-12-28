import {academyAuthorityRejected,academyEnrollmentIsActive} from "./academy-access.ts";

export type AcademyLearnerCertificate={
 id:string;enrollment_id:string;version_id:string;course_title:string;course_version:number;
 state:"ACTIVE"|"REVOKED";learning_access_state:"ACTIVE"|"REVOKED";
 verification_url:string;evidence_candidate_state:"PENDING_VERIFICATION";issued_at:string;
};
export type AcademyPublicCertificate={
 state:"ACTIVE"|"REVOKED";course_title:string;course_version:number;
 issued_at:string;qualification_status:"NOT_GRANTED";
};

const tokenPattern=/^[A-Za-z0-9_-]{32,200}$/;
const pathPattern=/^\/v1\/academy\/certificates\/verify\/([A-Za-z0-9_-]{32,200})$/;
export function academyVerificationToken(value:unknown):string|null{
 if(typeof value!=="string")return null;
 return pathPattern.exec(value)?.[1]??null;
}
export function academyPublicCertificatePath(value:unknown):string|null{
 const token=academyVerificationToken(value);
 return token?"/academy/certificates/"+token:null;
}
export function academyCertificateVerificationAPI(token:unknown):string|null{
 return typeof token==="string"&&tokenPattern.test(token)?"/v1/academy/certificates/verify/"+token:null;
}
function stringValue(value:unknown):value is string{return typeof value==="string"&&value.trim().length>0;}
function dateValue(value:unknown):value is string{return typeof value==="string"&&Number.isFinite(Date.parse(value));}
function stateValue(value:unknown):value is "ACTIVE"|"REVOKED"{return value==="ACTIVE"||value==="REVOKED";}
function versionValue(value:unknown):value is number{return Number.isSafeInteger(value)&&Number(value)>0;}

export function academyLearnerCertificateValid(value:unknown):value is AcademyLearnerCertificate{
 const c=value as Partial<AcademyLearnerCertificate>|null;
 return !!c&&stringValue(c.id)&&stringValue(c.enrollment_id)&&stringValue(c.version_id)&&stringValue(c.course_title)&&
  versionValue(c.course_version)&&stateValue(c.state)&&stateValue(c.learning_access_state)&&
  academyVerificationToken(c.verification_url)!==null&&dateValue(c.issued_at)&&
  c.evidence_candidate_state==="PENDING_VERIFICATION";
}
export function academyPublicCertificateValid(value:unknown):value is AcademyPublicCertificate{
 const c=value as Partial<AcademyPublicCertificate>|null;
 return !!c&&stateValue(c.state)&&stringValue(c.course_title)&&versionValue(c.course_version)&&
   dateValue(c.issued_at)&&c.qualification_status==="NOT_GRANTED";
}
export function academyCertificateHistory(value:unknown):AcademyLearnerCertificate[]{
 const list=(value as {certificates?:unknown}|null)?.certificates;
 if(!Array.isArray(list)||list.length>100||!list.every(academyLearnerCertificateValid)||
    new Set(list.map(item=>item.id)).size!==list.length||
    new Set(list.map(item=>item.enrollment_id)).size!==list.length)
  throw new Error("ACADEMY_CERTIFICATE_HISTORY_INVALID");
 return list;
}
export type AcademyCertificatePage={identity_id:string;certificates:AcademyLearnerCertificate[];next_cursor?:string};
const certificateUUID=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export function academyCertificatePagePath(after=""):string{
 return "/v1/academy/me/certificates?limit=20"+(after?"&after="+encodeURIComponent(after):"");
}
export function requireAcademyCertificatePage(value:unknown,owner?:string,after=""):AcademyCertificatePage{
 const page=value as Partial<AcademyCertificatePage>|null;
 const rows=academyCertificateHistory(value);
 if(!page||typeof page.identity_id!=="string"||!certificateUUID.test(page.identity_id))
  throw Error("Сервер не подтвердил возможность просмотра истории сертификатов.");
 if(owner!==undefined&&page.identity_id!==owner)
  throw Object.assign(new Error("Владелец истории сертификатов изменился."),{status:403});
 if(rows.length>20||rows.some(row=>!certificateUUID.test(row.id)||row.id===after)||
   (page.next_cursor!==undefined&&(!certificateUUID.test(page.next_cursor)||rows.length!==20||page.next_cursor!==rows.at(-1)?.id)))
  throw Error("Некорректная страница истории сертификатов.");
 return {identity_id:page.identity_id,certificates:rows,next_cursor:page.next_cursor};
}
export function requireAcademyOwnedCertificate(value:unknown,owner:string,enrollmentID:string):AcademyLearnerCertificate{
 const c=value as (Partial<AcademyLearnerCertificate>&{identity_id?:string})|null;
 if(!owner||!c||c.identity_id!==owner||!academyLearnerCertificateValid(c)||c.enrollment_id!==enrollmentID)
  throw Object.assign(new Error("Доступ к сертификату не подтверждён."),{status:403});
 return c;
}
// Public verification is deliberately anonymous. Only a fresh exact private
// owner read may obtain the public token from an authenticated history view.
export async function academyReadVerificationPath(selected:AcademyLearnerCertificate,owner:string,current:()=>boolean,
 read:(path:string,headers:Record<string,string>)=>Promise<unknown>):Promise<{path:string;certificate:AcademyLearnerCertificate}|null>{
 if(!owner||!current())return null;
 const value=await read(academyEnrollmentCertificatePath(selected.enrollment_id),{"X-Academy-Identity":owner});
 if(!current())return null;
 const credential=requireAcademyOwnedCertificate(value,owner,selected.enrollment_id);
 if(credential.id!==selected.id||credential.version_id!==selected.version_id||credential.course_version!==selected.course_version||
    credential.issued_at!==selected.issued_at||credential.verification_url!==selected.verification_url)
  throw Object.assign(new Error("Сертификат изменился. Обновите историю."),{status:403});
 const path=academyPublicCertificatePath(credential.verification_url);
 if(!path)throw Error("Некорректная ссылка сертификата.");
 return {path,certificate:credential};
}
export function academyEnrollmentCertificatePath(enrollmentID:string):string{
 return "/v1/academy/enrollments/"+encodeURIComponent(enrollmentID)+"/certificate";
}
// The strict route is unavailable on an old server instead of accepting a
// completion request whose expected owner it cannot enforce.
export function academyConfirmedCompletionPath(enrollmentID:string):string{
 return "/v1/academy/enrollments/"+encodeURIComponent(enrollmentID)+"/complete/confirmed-owner";
}

type Enrollment={id:string;version_id:string;state:string;access_state?:string;version_no?:number};
type Selection=Pick<Enrollment,"id"|"version_id">;
type Progress={enrolled:Enrollment;lessons:readonly {id:string;completed?:boolean}[]};
function progressComplete(selected:Selection,projection:Progress):boolean{
 const e=projection.enrolled;
 return e.id===selected.id&&e.version_id===selected.version_id&&e.state==="COMPLETED"&&academyEnrollmentIsActive(e)&&
   projection.lessons.length>0&&projection.lessons.every(l=>stringValue(l.id)&&l.completed===true)&&
   new Set(projection.lessons.map(l=>l.id)).size===projection.lessons.length;
}
export function academyCertificateMatchesEnrollment(selected:Selection,credential:unknown):credential is AcademyLearnerCertificate{
 return academyLearnerCertificateValid(credential)&&credential.enrollment_id===selected.id&&credential.version_id===selected.version_id;
}
export function academyCompletionCertificate(selected:Selection,projection:Progress,credential:unknown):AcademyLearnerCertificate|null{
 if(!progressComplete(selected,projection)||!academyCertificateMatchesEnrollment(selected,credential)||
   credential.state!=="ACTIVE"||credential.learning_access_state!=="ACTIVE"||
   (projection.enrolled.version_no!==undefined&&credential.course_version!==projection.enrolled.version_no))return null;
 return credential;
}
function matchesWriteReceipt(receipt:unknown,cert:AcademyLearnerCertificate):boolean{
 const r=receipt as Partial<AcademyLearnerCertificate>|null;
 return !!r&&r.id===cert.id&&r.enrollment_id===cert.enrollment_id&&r.version_id===cert.version_id&&
    r.state===cert.state&&r.verification_url===cert.verification_url&&
    r.evidence_candidate_state===cert.evidence_candidate_state&&dateValue(r.issued_at)&&
    Date.parse(r.issued_at)===Date.parse(cert.issued_at);
}

// Exactly one command. On lost response, trust only the current signed
// enrollment, completed lessons, and exact canonical credential read.
// Never accept an acknowledged but contradictory response or replay a write
// automatically. The independent historical credential remains read-only.
export async function academyFinishWithReadback<P extends Progress>(
 selected:Selection,current:()=>boolean,write:()=>Promise<unknown>,
 readProgress:()=>Promise<P>,readCertificate:()=>Promise<unknown>,
):Promise<{projection:P;certificate:AcademyLearnerCertificate|null;recovered:boolean;problem?:unknown}|null>{
 if(!current())return null;
 let receipt:unknown,problem:unknown,failed=false;
 try{receipt=await write()}catch(error){failed=true;problem=error;}
 if(!current())return null;
 // An old-node 404 or a definitive business/authority rejection proves
 // this attempt was not admitted. Only ambiguous failures allow recovery.
 const status=(problem as {status?:unknown}|null)?.status;
 if(failed&&(academyAuthorityRejected(problem,true)||status===400||status===409||status===422||
   typeof status==="number"&&status>=300&&status<400))throw problem;
 const projection=await readProgress();
 if(!current())return null;
 if(!progressComplete(selected,projection))return {projection,certificate:null,recovered:false,problem};
 const value=await readCertificate();
 if(!current())return null;
 const credential=academyCompletionCertificate(selected,projection,value);
 if(!credential||(!failed&&!matchesWriteReceipt(receipt,credential)))return {projection,certificate:null,recovered:false,problem};
 return {projection,certificate:credential,recovered:failed};
}
