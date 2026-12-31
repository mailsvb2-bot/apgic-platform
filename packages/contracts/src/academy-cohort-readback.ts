import {requirePrerequisiteItems,prerequisiteLabel,type AcademyVersionPrerequisite} from "./academy-author-prerequisites.ts";
import {academyAuthorityRejected} from "./academy-access.ts";

const uuid=/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i;
export type AcademyLearnerCohort={id:string;version_id:string;label:string;capacity:number;members:number;is_member?:boolean;can_join?:boolean;starts_at?:string;enrollment_closes_at?:string;unmet_prerequisites?:AcademyVersionPrerequisite[]};
export type AcademyCohortScope={owner:string;enrollment:string;version:string};
export type AcademyCohortRequest=(path:string,body:unknown|undefined,owner:string)=>Promise<unknown>;
export type AcademyCohortPage={identity_id:string;enrollment_id:string;version_id:string;cohorts:AcademyLearnerCohort[];next_cursor?:string};
const invalid=()=>Object.assign(new Error("ACADEMY_COHORT_SCOPE_INVALID"),{status:403});
function id(x:unknown):x is string{return typeof x==="string"&&uuid.test(x)}
function cursorValid(cursor:unknown,enrollment:string){return typeof cursor==="string"&&cursor.startsWith(enrollment+".")&&id(cursor.slice(enrollment.length+1))}
export function requireAcademyCohortPage(value:unknown,scope:AcademyCohortScope,selected=""):AcademyCohortPage{
 const p=value as AcademyCohortPage;
 if(!p||!id(scope.owner)||!id(scope.enrollment)||!id(scope.version)||p.identity_id!==scope.owner||p.enrollment_id!==scope.enrollment||p.version_id!==scope.version||!Array.isArray(p.cohorts)||p.cohorts.length>100)throw invalid();
 const seen=new Set<string>();
 for(const h of p.cohorts){if(!h||!id(h.id)||seen.has(h.id)||h.version_id!==scope.version||typeof h.label!=="string"||!h.label.trim()||!Number.isSafeInteger(h.capacity)||h.capacity<0||!Number.isSafeInteger(h.members)||h.members<0||h.is_member!==undefined&&typeof h.is_member!=="boolean"||h.can_join!==undefined&&typeof h.can_join!=="boolean"||h.starts_at!==undefined&&!Number.isFinite(Date.parse(h.starts_at))||h.enrollment_closes_at!==undefined&&!Number.isFinite(Date.parse(h.enrollment_closes_at)))throw invalid();if(h.unmet_prerequisites!==undefined){const unmet=requirePrerequisiteItems(h.unmet_prerequisites,scope.version);if(unmet.length&&h.can_join!==false)throw invalid();}seen.add(h.id)}
 if(p.next_cursor!==undefined&&(!cursorValid(p.next_cursor,scope.enrollment)||p.next_cursor!==scope.enrollment+"."+p.cohorts.at(-1)?.id))throw invalid();
 if(selected&&(!id(selected)||p.cohorts.length!==1||p.cohorts[0].id!==selected||p.next_cursor!==undefined))throw invalid();
 return p;
}
export async function readAcademyCohortPage(request:AcademyCohortRequest,scope:AcademyCohortScope,cursor="",selected=""){
 if(!id(scope.owner)||!id(scope.enrollment)||!id(scope.version)||cursor&&!cursorValid(cursor,scope.enrollment)||selected&&!id(selected)||cursor&&selected)throw invalid();
 const path="/v1/academy/enrollments/"+scope.enrollment+"/cohorts?limit=20"+(cursor?"&cursor="+encodeURIComponent(cursor):"")+(selected?"&selected="+selected:"");
 return requireAcademyCohortPage(await request(path,undefined,scope.owner),scope,selected);
}
export function academyCohortPrerequisiteLabels(h:AcademyLearnerCohort){return (h.unmet_prerequisites??[]).map(prerequisiteLabel);}
export function academyCohortCanJoin(h:AcademyLearnerCohort,now=Date.now()){
 return h.can_join!==false&&!(h.unmet_prerequisites?.length)&&!h.is_member&&h.capacity>h.members&&!!h.starts_at&&Date.parse(h.starts_at)>now&&(!h.enrollment_closes_at||Date.parse(h.enrollment_closes_at)>now);
}
/** One explicit mutation. If ACK is lost, only the exact existing membership
 * is read back. Authority denial is not an ambiguous result. */
export async function confirmAcademyCohortJoin(request:AcademyCohortRequest,scope:AcademyCohortScope,cohort:string,readOnly=false){
 const read=async()=> (await readAcademyCohortPage(request,scope,"",cohort)).cohorts[0];
 const before=await read();
 if(readOnly||before.is_member||!academyCohortCanJoin(before))return before;
 try{await request("/v1/academy/cohorts/"+cohort+"/join",{enrollment_id:scope.enrollment},scope.owner)}
 catch(error){if(academyAuthorityRejected(error,true))throw error}
 return read();
}
