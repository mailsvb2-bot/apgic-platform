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
export function academyEnrollmentCertificatePath(enrollmentID:string):string{
 return "/v1/academy/enrollments/"+encodeURIComponent(enrollmentID)+"/certificate";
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
 if(failed&&academyAuthorityRejected(problem))throw problem;
 const projection=await readProgress();
 if(!current())return null;
 if(!progressComplete(selected,projection))return {projection,certificate:null,recovered:false,problem};
 const value=await readCertificate();
 if(!current())return null;
 const credential=academyCompletionCertificate(selected,projection,value);
 if(!credential||(!failed&&!matchesWriteReceipt(receipt,credential)))return {projection,certificate:null,recovered:false,problem};
 return {projection,certificate:credential,recovered:failed};
}
