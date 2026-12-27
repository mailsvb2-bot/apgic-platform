import {academyEnrollmentIsActive} from "./academy-access.ts";
const uuid=/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i;
export type ResumeEnrollment={id:string;version_id:string;state:string;access_state?:string;identity_id?:string};
export type EnrollmentProgress={action:"ACCESS_REVOKED"|"REVIEW_REQUIRED"|"CHECK_CERTIFICATE"|"COMPLETE_COURSE"|"CONTINUE_LESSON"|"WAIT_REVIEW"|"WAIT_RELEASE";total:number;completed:number;next_lesson_id?:string};
export type EnrollmentPage<E extends ResumeEnrollment>={identity_id?:string;enrollments:E[];next_cursor?:string;progress?:EnrollmentProgress};
const labels:Record<EnrollmentProgress["action"],string>={ACCESS_REVOKED:"Доступ отозван.",REVIEW_REQUIRED:"Для продолжения требуется проверка условий обучения.",CHECK_CERTIFICATE:"Курс завершён; проверьте выданный сертификат.",COMPLETE_COURSE:"Все уроки выполнены. Можно завершить курс.",CONTINUE_LESSON:"Продолжите следующий доступный урок.",WAIT_REVIEW:"Ожидается проверка задания преподавателем.",WAIT_RELEASE:"Ожидается открытие следующего урока."};
export function academyEnrollmentPagePath(after="",selected=""):string{
 if(after&&selected||after&&!uuid.test(after)||selected&&!uuid.test(selected))throw Error("ACADEMY_ENROLLMENT_INVALID_CURSOR");
 return "/v1/academy/my-enrollments"+(after?"?after="+encodeURIComponent(after):selected?"?selected="+encodeURIComponent(selected):"");
}
export function requireAcademyEnrollmentPage<E extends ResumeEnrollment>(value:unknown,expected?:string,selected?:string):EnrollmentPage<E>{
 const page=value as EnrollmentPage<E>;
 if(!page||!Array.isArray(page.enrollments)||page.enrollments.length>100||page.enrollments.some(e=>!e||!uuid.test(e.id)||!uuid.test(e.version_id)||!["ACTIVE","COMPLETED","REVOKED"].includes(e.state)||!["ACTIVE","REVOKED"].includes(e.access_state??"")||(e.identity_id!==undefined&&e.identity_id!==page.identity_id))||new Set(page.enrollments.map(e=>e.id)).size!==page.enrollments.length||page.identity_id!==undefined&&!uuid.test(page.identity_id)||expected!==undefined&&page.identity_id!==expected||page.next_cursor!==undefined&&(!uuid.test(page.next_cursor)||page.enrollments.at(-1)?.id!==page.next_cursor))throw Object.assign(Error("Список обучений не подтверждён сервером."),{status:403});
 // Legacy fixtures/clients omit owner and summary. Exact new responses must
 // contain one row and a valid summary, not a local guess from a cached list.
 if(selected&&page.identity_id!==undefined&&(page.enrollments.length!==1||page.enrollments[0].id!==selected||!page.progress))throw Error("ACADEMY_ENROLLMENT_EXACT_INVALID");
 if(page.progress){const p=page.progress,e=page.enrollments[0];if(!selected||!e||!Object.hasOwn(labels,p.action)||!Number.isSafeInteger(p.total)||!Number.isSafeInteger(p.completed)||p.completed<0||p.total<p.completed||(p.action==="CONTINUE_LESSON"?!p.next_lesson_id||!uuid.test(p.next_lesson_id)||p.completed===p.total:p.next_lesson_id!==undefined)||(p.action==="ACCESS_REVOKED"?(academyEnrollmentIsActive(e)||p.total!==0||p.completed!==0):!academyEnrollmentIsActive(e))||(p.action==="CHECK_CERTIFICATE"&&(e.state!=="COMPLETED"||p.total===0||p.completed!==p.total))||(p.action==="COMPLETE_COURSE"&&(e.state!=="ACTIVE"||p.total===0||p.completed!==p.total)))throw Error("ACADEMY_PROGRESS_INVALID");}
 return page;
}
export const academyProgressLabel=(p:EnrollmentProgress)=>labels[p.action];
export function academyMergeExactEnrollment<E extends ResumeEnrollment>(existing:readonly E[],exact:readonly E[]):E[]{
 return existing.map(item=>exact.find(candidate=>candidate.id===item.id)??item);
}
