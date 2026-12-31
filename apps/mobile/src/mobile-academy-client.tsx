import NativeAcademyLearningNotifications from "./native-academy-learning-notifications.tsx";
import {freeEnrollmentIntent,confirmFreeEnrollment,FreeEnrollmentUnconfirmed,type FreeEnrollmentIntent} from "../../../packages/contracts/src/academy-free-enrollment.ts";
import {openNativeAcademyHistoryExport} from "./native-academy-history-export.ts";
import React,{useCallback,useEffect,useRef,useState} from "react";
import {AppState,Linking,Pressable,Text,TextInput,View} from "react-native";
import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import {AcademyAccessError,academyOptional,academySessionRejected,academyReadWithDeadline,academyMutationReadback} from "./mobile-academy-session.ts";
import {confirmAcademyGrade,requireAcademyReviewQueue,academyReviewQueuePagePath} from "../../../packages/contracts/src/academy-review-confirmation.ts";
import {confirmAcademyLesson} from "../../../packages/contracts/src/academy-lesson-completion.ts";
import {academyCanRequestEnrollment,academyEnrollmentIsActive,academyEnrollmentStillActive,academyAuthorityRejected,readAcademyLearning,watchAcademyEnrollment,academyAuthorOutlineIsValid,watchAcademyAuthorOutline,academyAppealStateLabel,academyReviewDecision,watchAcademyReviewQueue,type AcademyReviewAttempt,type AcademyReviewDecision} from "../../../packages/contracts/src/academy-access.ts";
import {requireAcademyEnrollmentPage,academyProgressLabel,academyMergeExactEnrollment,requireAcademyCurrentEnrollment,academyConfirmedEnrollmentReplacement,academyChangedEnrollment,AcademyEnrollmentChanged,type EnrollmentProgress} from "../../../packages/contracts/src/academy-enrollment-resume.ts";
import {readAcademyCohortPage,requireAcademyCohortPage,confirmAcademyCohortJoin,academyCohortCanJoin,academyCohortPrerequisiteLabels,type AcademyLearnerCohort} from "../../../packages/contracts/src/academy-cohort-readback.ts";
import {readAssessment,createAssessmentIntent,confirmAssessment,confirmAssessmentAppeal,reconcileAssessmentConflict,type AssessmentSnapshot,type AssessmentIntent} from "../../../packages/contracts/src/academy-assessment-readback.ts";
import {readNativeAcademyEnrollmentPage} from "./mobile-academy-resume.ts";
import NativeAcademyAppealReview from "./mobile-academy-appeal-review.tsx";
import NativeAcademyEducationalOutcomes from "./mobile-academy-educational-outcomes.tsx";
import type {OutcomeRequest} from "../../../packages/contracts/src/academy-educational-outcomes.ts";
import {academyCertificatePagePath,requireAcademyCertificatePage,requireAcademyOwnedCertificate,academyReadVerificationPath,academyCompletionCertificate,academyEnrollmentCertificatePath,academyConfirmedCompletionPath,academyFinishWithReadback,type AcademyLearnerCertificate} from "../../../packages/contracts/src/academy-completion.ts";
import {bankOrderLabel,bankFiscalReceiptLabel,academyBankNoticeLabels,academyBankNoticeDeliveryLabel,type BankHistory} from "../../../packages/contracts/src/academy-bank-purchase.ts";
import {nativeCoursePurchase,readNativeCoursePurchases,openNativePurchasedCourse} from "./mobile-academy-purchase.ts";
import NativeAcademyLessonVideos,{type FetchManifest} from "./mobile-academy-videos.tsx";

export type NativeAcademyNotifications={enabled:boolean;learning_updates:boolean;assessment_results:boolean;certificate_updates:boolean};
export type NativeAcademyCourse={
 id:string;title:string;description:string;version_no:number;version_id:string;access_mode?:"FREE"|"PAID"|"UNLISTED";price_minor?:number;currency?:string;
};
export type NativeAcademyEnrollment={
 id:string;identity_id?:string;version_id:string;course_id?:string;course_title?:string;version_no?:number;state:"ACTIVE"|"COMPLETED"|"REVOKED";access_state?:"ACTIVE"|"REVOKED";
};
export type NativeAcademyLesson={
 id:string;title:string;kind:"READING"|"VIDEO"|"ASSESSMENT";body?:string;completed:boolean;available?:boolean;
};
export type NativeAcademyCertificate=AcademyLearnerCertificate;
export type NativeLearnerCertificate=AcademyLearnerCertificate;
export type NativeAcademyAttempt={id:string;lesson_id:string;result:"PENDING"|"PASSED"|"FAILED";score?:number;attempt_no:number};
export type NativeAcademyCohort=AcademyLearnerCohort;
export type NativeAcademyAppeal={id:string;attempt_id:string;state:string;reason:string};
import {readAcademyCatalogPage,normalizeAcademyCatalogQuery} from "../../../packages/contracts/src/academy-public-catalog.ts";
import {academyAuthorCoursePagePath,requireAcademyAuthorCoursePage} from "../../../packages/contracts/src/academy-author-course-page.ts";
type NativeAuthorCourse=NativeAcademyCourse&{state:string};
type NativeAuthorOutline={state:string;version_id:string;modules:{id:string;title:string;ordinal:number}[];lessons:(NativeAcademyLesson&{module_id:string;ordinal:number;passing_score?:number})[]};
type AcademyFetch=(url:string,init?:RequestInit)=>Promise<Response>;

export async function academyRequest<T>(
 path:string,method:"GET"|"POST"="GET",fetchImpl:AcademyFetch=fetch,origin=canonicalAPGICOrigin,body?:unknown,signal?:AbortSignal,extraHeaders?:Record<string,string>,redirect?:RequestRedirect,
):Promise<T>{
 const response=await fetchImpl(new URL(path,origin).toString(),{
  method,credentials:"include",cache:"no-store",signal,redirect,headers:{"Accept":"application/json","Content-Type":"application/json",...extraHeaders},
  body:body===undefined?undefined:JSON.stringify(body),
 });
 // Even a malformed 401 response must revoke the local view of identity data.
 let value:unknown;
 try{value=await response.json()}
 catch{
  if(!response.ok)throw new AcademyAccessError(response.status,"ACADEMY_UNAVAILABLE");
  throw new Error("ACADEMY_INVALID_RESPONSE");
 }
 if(!response.ok){
  const err=(value??{}) as {message_safe?:string;code?:string};
  throw new AcademyAccessError(response.status,err.message_safe||err.code||"ACADEMY_UNAVAILABLE",typeof err.code==="string"?err.code:undefined);
 }
 return value as T;
}

const educationalOutcomeRequest:OutcomeRequest=(path,owner,signal)=>academyRequest<unknown>(path,"GET",fetch,canonicalAPGICOrigin,undefined,signal,owner?{"X-Academy-Identity":owner}:undefined);
const appealReviewRequest=<T,>(path:string,method:"GET"|"POST",body:unknown,signal:AbortSignal,owner?:string)=>academyRequest<T>(path,method,fetch,canonicalAPGICOrigin,body,signal,owner?{"X-Academy-Identity":owner}:undefined,"error");
const purchaseRequest=(path:string,method:"GET"|"POST",body?:unknown,headers?:Record<string,string>,signal?:AbortSignal)=>academyRequest<unknown>(path,method,fetch,canonicalAPGICOrigin,body,signal,headers);
const nativeResumeRead=(path:string,headers?:Record<string,string>,signal?:AbortSignal)=>academyRequest<unknown>(path,"GET",fetch,canonicalAPGICOrigin,undefined,signal,headers);
const nativeVideoManifest:FetchManifest=(path,signal)=>academyRequest(path,"GET",fetch,canonicalAPGICOrigin,undefined,signal);

export function AcademySurface(){
 const [purchases,setPurchases]=useState<BankHistory|null>(null);
 const purchasesIdentity=useRef<string|null>(null);
 const watchedPurchases=useRef(false);
 const [courses,setCourses]=useState<NativeAcademyCourse[]>([]);
 const [freePending,setFreePending]=useState<FreeEnrollmentIntent|null>(null);
 const [catalogNext,setCatalogNext]=useState(""),[catalogPrevious,setCatalogPrevious]=useState<string[]>([]),catalogAfter=useRef("");
 const [catalogQuery,setCatalogQuery]=useState(""),[catalogSearch,setCatalogSearch]=useState("");
 const [ownedCourses,setOwnedCourses]=useState<NativeAuthorCourse[]>([]);
 const [authorNext,setAuthorNext]=useState(""),[authorPrevious,setAuthorPrevious]=useState<string[]>([]);
 const authorOwner=useRef<string|undefined>(undefined),authorAfter=useRef("");
 const [preview,setPreview]=useState<{course:NativeAuthorCourse;outline:NativeAuthorOutline}|null>(null);
 const [previewIndex,setPreviewIndex]=useState(0);
 const projectionEpoch=useRef(0);
 const actionEpoch=useRef(0);
 const actionRunning=useRef(false);
 useEffect(()=>()=>{projectionEpoch.current++;actionEpoch.current++;},[]);
 const [verifiedCourseIDs,setVerifiedCourseIDs]=useState<string[]>([]);
 const [enrollments,setEnrollments]=useState<NativeAcademyEnrollment[]>([]);
 const [enrollmentNext,setEnrollmentNext]=useState("");
 const [enrollmentPrevious,setEnrollmentPrevious]=useState<string[]>([]);
 const [enrollmentProgress,setEnrollmentProgress]=useState<EnrollmentProgress|null>(null);
 const enrollmentOwner=useRef<string|undefined>(undefined),enrollmentAfter=useRef("");
 const [lessons,setLessons]=useState<NativeAcademyLesson[]>([]);
 const [selected,setSelected]=useState<NativeAcademyEnrollment|null>(null);
 const [certificate,setCertificate]=useState<NativeAcademyCertificate|null>(null);
 const [certificates,setCertificates]=useState<NativeLearnerCertificate[]>([]);
 const [certificateNext,setCertificateNext]=useState(""),[certificatePrevious,setCertificatePrevious]=useState<string[]>([]);
 const certificateOwner=useRef<string|undefined>(undefined),certificateAfter=useRef("");
 const clearCertificateHistory=useCallback(()=>{
  certificateOwner.current=undefined;certificateAfter.current="";
  setCertificates([]);setCertificateNext("");setCertificatePrevious([]);setCertificate(null);
 },[]);
 const [attempts,setAttempts]=useState<NativeAcademyAttempt[]>([]);
 const [attemptHistoryUnavailable,setAttemptHistoryUnavailable]=useState(false);
 const [appeals,setAppeals]=useState<NativeAcademyAppeal[]>([]);
 const [appealsUnavailable,setAppealsUnavailable]=useState(false);
 const [cohorts,setCohorts]=useState<NativeAcademyCohort[]>([]);
 const [cohortNext,setCohortNext]=useState(""),[cohortPrevious,setCohortPrevious]=useState<string[]>([]),[cohortPending,setCohortPending]=useState<string[]>([]);
 const cohortCursor=useRef("");
 const [appealReasons,setAppealReasons]=useState<Record<string,string>>({});
 const [status,setStatus]=useState("Откройте каталог, чтобы посмотреть доступные курсы.");
 const [appealReviewGeneration,setAppealReviewGeneration]=useState(0);
 const reviewOwner=useRef<string|undefined>(undefined);
 const reviewAfter=useRef("");const [reviewNext,setReviewNext]=useState(""),[reviewPrevious,setReviewPrevious]=useState<string[]>([]);
 const [reviewQueue,setReviewQueue]=useState<AcademyReviewAttempt[]|null>(null);
 const [reviewDraft,setReviewDraft]=useState<AcademyReviewAttempt|null>(null);
 const [reviewScore,setReviewScore]=useState("");
 const [reviewEvidence,setReviewEvidence]=useState("");
 const [reviewPending,setReviewPending]=useState<AcademyReviewDecision|null>(null);
 const clearReview=useCallback(()=>{
  reviewOwner.current=undefined;reviewAfter.current="";setReviewNext("");setReviewPrevious([]);setReviewQueue(null);setReviewDraft(null);setReviewScore("");setReviewEvidence("");setReviewPending(null);
 },[]);
 const [busy,setBusy]=useState(false);
 const [assessmentExact,setAssessmentExact]=useState<Record<string,AssessmentSnapshot>>({});
 const [assessmentPending,setAssessmentPending]=useState<Record<string,AssessmentIntent>>({});
 const [assessmentConflicts,setAssessmentConflicts]=useState<Record<string,boolean>>({});
 const assessmentLock=useRef(false);
 const [assessmentAnswers,setAssessmentAnswers]=useState<Record<string,string>>({});
 const clearLearning=useCallback(()=>{
  setSelected(null);setLessons([]);setEnrollmentProgress(null);setCertificate(null);setAttempts([]);setAttemptHistoryUnavailable(false);
  setAppeals([]);setAppealsUnavailable(false);setCohorts([]);setCohortNext("");setCohortPrevious([]);setCohortPending([]);cohortCursor.current="";setAppealReasons({});setAssessmentAnswers({});setAssessmentExact({});setAssessmentPending({});setAssessmentConflicts({});
 },[]);
 useEffect(()=>{
  const subscription=AppState.addEventListener("change",state=>{
   if(state!=="active"){
    // A backgrounded screen may resume with a different signed account.
    // Close protected author and learner projections and invalidate reads.
    projectionEpoch.current++;actionEpoch.current++;actionRunning.current=false;setBusy(false);setFreePending(null);setCourses([]);setCatalogNext("");setCatalogPrevious([]);catalogAfter.current="";setPreview(null);setOwnedCourses([]);authorOwner.current=undefined;authorAfter.current="";setAuthorNext("");setAuthorPrevious([]);setEnrollments([]);enrollmentOwner.current=undefined;enrollmentAfter.current="";setEnrollmentNext("");setEnrollmentPrevious([]);
    setVerifiedCourseIDs([]);clearCertificateHistory();setPurchases(null);clearLearning();clearReview();setAppealReviewGeneration(value=>value+1);
   }
  });
  return ()=>subscription.remove();
 },[clearLearning,clearReview,clearCertificateHistory]);
 const invalidateIdentity=useCallback(()=>{
  projectionEpoch.current++;actionEpoch.current++;actionRunning.current=false;setBusy(false);
  setFreePending(null);setCourses([]);setCatalogNext("");setCatalogPrevious([]);catalogAfter.current="";setOwnedCourses([]);authorOwner.current=undefined;authorAfter.current="";setAuthorNext("");setAuthorPrevious([]);setPreview(null);setVerifiedCourseIDs([]);setEnrollments([]);enrollmentOwner.current=undefined;enrollmentAfter.current="";setEnrollmentNext("");setEnrollmentPrevious([]);setPurchases(null);purchasesIdentity.current=null;watchedPurchases.current=false;
  clearLearning();clearReview();setAppealReviewGeneration(value=>value+1);clearCertificateHistory();
  setStatus("Сессия завершилась. Войдите снова.");
 },[clearLearning,clearReview,clearCertificateHistory]);
 const closeChangedLearning=useCallback((error:unknown,replacement?:NativeAcademyEnrollment)=>{
  if(academyAuthorityRejected(error,true)){invalidateIdentity();if(!academySessionRejected(error))setStatus(error instanceof Error?error.message:"Доступ к обучению не подтверждён.");return;}
  const confirmed=replacement??academyChangedEnrollment<NativeAcademyEnrollment>(error,enrollmentOwner.current);
  projectionEpoch.current++;actionEpoch.current++;actionRunning.current=false;setBusy(false);clearLearning();
  if(confirmed){
   if(error instanceof AcademyEnrollmentChanged&&error.owner)enrollmentOwner.current=error.owner;
   setEnrollments(existing=>academyMergeExactEnrollment(existing,[confirmed]));
  }else{setEnrollments([]);enrollmentOwner.current=undefined;enrollmentAfter.current="";setEnrollmentNext("");setEnrollmentPrevious([]);}
  clearCertificateHistory();setVerifiedCourseIDs([]);
  setStatus("Доступ к открытому курсу больше не подтверждён. Откройте актуальное обучение повторно.");
 },[clearLearning,invalidateIdentity,clearCertificateHistory]);
 // The same bounded authority lifecycle protects both author and learner views.
 useEffect(()=>{
  if(!preview)return;
  const epoch=projectionEpoch.current;
  return watchAcademyAuthorOutline(preview.outline,
   signal=>academyRequest<NativeAuthorOutline>(`/v1/academy/courses/${encodeURIComponent(preview.course.id)}/versions/${encodeURIComponent(preview.course.version_id)}/outline`,"GET",fetch,canonicalAPGICOrigin,undefined,signal),
   ()=>epoch===projectionEpoch.current&&AppState.currentState==="active",
   error=>{
    if(academySessionRejected(error)){invalidateIdentity();return;}
    projectionEpoch.current++;actionEpoch.current++;actionRunning.current=false;setBusy(false);
    setPreview(null);setOwnedCourses([]);
    setStatus("Предпросмотр закрыт: доступ или версия курса изменились. Откройте курс повторно.");
   });
 },[preview,invalidateIdentity]);
 // A reader may leave this screen open while the server revokes the exact
 // enrollment from another device. All lesson kinds (including text and
 // assessment), private progress and buffered video must close together.
 useEffect(()=>{
  if(!selected)return;
  const epoch=projectionEpoch.current;
  return watchAcademyEnrollment(selected,
   signal=>readNativeAcademyEnrollmentPage<NativeAcademyEnrollment>(nativeResumeRead,"",selected.id,enrollmentOwner.current,signal),
   ()=>epoch===projectionEpoch.current&&AppState.currentState==="active",
   (current,data)=>{const page=requireAcademyEnrollmentPage<NativeAcademyEnrollment>(data,enrollmentOwner.current,selected.id);setEnrollmentProgress(page.progress??null);setEnrollments(existing=>academyMergeExactEnrollment(existing,current));},
   (error,current)=>{
    closeChangedLearning(error,current?academyConfirmedEnrollmentReplacement(current,selected):undefined);
   });
 },[selected,closeChangedLearning]);
 const act=useCallback(async(work:(current:()=>boolean)=>Promise<void>)=>{
  if(AppState.currentState!=="active"||actionRunning.current)return;
  actionRunning.current=true;
  const epoch=++actionEpoch.current;
  const current=()=>epoch===actionEpoch.current&&AppState.currentState==="active";
  setBusy(true);
  try{await work(current)}catch(error){
   if(!current())return;
   if(academySessionRejected(error)){
    // The screen persists across native account/session changes. Never keep
    // previously fetched learner or purchase evidence when the server denies
    // the current signed session.
    invalidateIdentity();
   }else{
    setStatus(error instanceof Error?error.message:"Образовательный сервис недоступен.");
   }
  }finally{if(current()){actionRunning.current=false;setBusy(false)}}
 },[invalidateIdentity]);
 const applyPurchases=useCallback((history:BankHistory)=>{
  if(purchasesIdentity.current&&purchasesIdentity.current!==history.identity_id){invalidateIdentity();return false;}
  purchasesIdentity.current=history.identity_id;setPurchases(history);return true;
 },[invalidateIdentity]);
 const refreshPurchases=useCallback(async(current:()=>boolean,cursor="")=>{
  watchedPurchases.current=true;
  let history:BankHistory;
  try{history=await academyReadWithDeadline(signal=>readNativeCoursePurchases(purchaseRequest,cursor,signal),10000);}
  catch(error){if(current())setPurchases(null);throw error;}
  if(!current())return;
  if(cursor){
   if(purchasesIdentity.current!==history.identity_id){invalidateIdentity();return;}
   setPurchases(previous=>previous?.identity_id===history.identity_id?{...history,orders:[...previous.orders,...history.orders.filter(row=>!previous.orders.some(old=>old.order_id===row.order_id))]}:history);
  }else if(applyPurchases(history)){
   const access=await academyRequest<{course_ids:string[]}>("/v1/academy/me/course-access");
   if(current()&&Array.isArray(access.course_ids))setVerifiedCourseIDs(access.course_ids);
  }
 },[applyPurchases,invalidateIdentity]);
 useEffect(()=>{
  const session=AppState.addEventListener("change",state=>{
   if(state==="active"&&watchedPurchases.current)void act(current=>refreshPurchases(current));
  });
  return()=>session.remove();
 },[act,refreshPurchases]);
 const purchase=async(course:string,readOnly:boolean,current:()=>boolean,expectedOrder?:string)=>{
  watchedPurchases.current=true;
  const outcome=await nativeCoursePurchase(purchaseRequest,course,readOnly,current,purchasesIdentity.current,expectedOrder);
  if(!outcome||!current()||!applyPurchases(outcome.history))return;
  setStatus(outcome.status?bankOrderLabel(outcome.status):"Заказ на сервере пока не найден.");
  if(outcome.redirect){await Linking.openURL(outcome.redirect);return;}
  const access=await academyReadWithDeadline(signal=>academyRequest<{course_ids:string[]}>("/v1/academy/me/course-access","GET",fetch,canonicalAPGICOrigin,undefined,signal),10000);
  if(current()&&Array.isArray(access.course_ids))setVerifiedCourseIDs(access.course_ids);
 };
 const readLearning=useCallback(async(e:NativeAcademyEnrollment)=>{
  const read=<T,>(path:string,essential:boolean)=>academyReadWithDeadline(
   signal=>academyRequest<T>(path,"GET",fetch,canonicalAPGICOrigin,undefined,signal),essential?15000:5000);
  // The actual server enrollment must still be the same active version.
  // Never repopulate learning content from a stale enrollment object.
  const current=await academyReadWithDeadline(signal=>readNativeAcademyEnrollmentPage<NativeAcademyEnrollment>(nativeResumeRead,"",e.id,enrollmentOwner.current??certificateOwner.current,signal),15000);
  const enrolled=requireAcademyCurrentEnrollment(current,e),cohortOwner=current.identity_id;
  const data=await readAcademyLearning<NativeAcademyLesson,NativeAcademyAttempt,NativeAcademyAppeal,NativeAcademyCohort>(enrolled.id,<T,>(path:string,essential:boolean)=>path.endsWith("/cohorts")&&cohortOwner?academyReadWithDeadline(signal=>academyRequest<T>(path,"GET",fetch,canonicalAPGICOrigin,undefined,signal,{"X-Academy-Identity":cohortOwner}),5000).then(value=>{if((value as {identity_id?:string})?.identity_id!==undefined)requireAcademyCohortPage(value,{owner:cohortOwner,enrollment:enrolled.id,version:enrolled.version_id});return value;}):read<T>(path,essential));
  const latest=await academyReadWithDeadline(signal=>readNativeAcademyEnrollmentPage<NativeAcademyEnrollment>(nativeResumeRead,"",enrolled.id,current.identity_id,signal),10000);
  const verified=requireAcademyCurrentEnrollment(latest,enrolled);
  return {...data,enrolled:verified,enrollments:latest.enrollments,progress:latest.progress??null,owner:latest.identity_id};
 },[]);
 const readExactCertificate=useCallback(async(enrollmentID:string,owner=enrollmentOwner.current)=>{
  if(!owner)throw Error("Владелец сертификата не подтверждён.");
  const value=await academyReadWithDeadline(signal=>nativeResumeRead(academyEnrollmentCertificatePath(enrollmentID),{"X-Academy-Identity":owner},signal),5000);
  return requireAcademyOwnedCertificate(value,owner,enrollmentID);
 },[]);
 async function loadCertificatePage(after:string,current:()=>boolean){
  const owner=certificateOwner.current??enrollmentOwner.current;
  if(after&&!owner)throw Error("Владелец истории сертификатов не подтверждён.");
  try{
   const page=requireAcademyCertificatePage(await academyReadWithDeadline(signal=>nativeResumeRead(academyCertificatePagePath(after),owner?{"X-Academy-Identity":owner}:undefined,signal),10000),owner,after);
   if(!current())return false;
   if(enrollmentOwner.current&&enrollmentOwner.current!==page.identity_id){invalidateIdentity();return false;}
   certificateOwner.current=page.identity_id;certificateAfter.current=after;setCertificates(page.certificates);setCertificateNext(page.next_cursor??"");
   setStatus(page.certificates.length?"Ваши выданные сертификаты.":"Сертификатов пока нет.");
   return true;
  }catch(error){if(current()){if(academyAuthorityRejected(error,true))invalidateIdentity();else clearCertificateHistory();}throw error;}
 }
 async function openCertificate(selected:NativeLearnerCertificate,current:()=>boolean){
  const owner=certificateOwner.current??enrollmentOwner.current;
  if(!owner)throw Error("Владелец сертификата не подтверждён.");
  try{
   const result=await academyReadVerificationPath(selected,owner,current,(path,headers)=>academyReadWithDeadline(signal=>nativeResumeRead(path,headers,signal),5000));
   if(!result||!current())return;
   await Linking.openURL(new URL(result.path,canonicalAPGICOrigin).toString());
  }catch(error){if(current()){if(academyAuthorityRejected(error,true))invalidateIdentity();else clearCertificateHistory();}throw error;}
 }
 async function startFreeEnrollment(current:()=>boolean,selected?:NativeAcademyCourse){
  let intent=freePending;
  try{
   if(!intent){
    if(!selected||selected.access_mode!=="FREE")return;
    const owner=enrollmentOwner.current??authorOwner.current;
    const page=await academyReadWithDeadline(signal=>readNativeAcademyEnrollmentPage<NativeAcademyEnrollment>(nativeResumeRead,"","",owner,signal),10000);
    if(!current())return;
    if(!page.identity_id)throw Error("Текущая сессия не подтверждена.");
    enrollmentOwner.current=page.identity_id;
    intent=freeEnrollmentIntent(page.identity_id,selected.id,selected.version_id);setFreePending(intent);
   }
   const result=await confirmFreeEnrollment(intent,(path,body,headers)=>academyReadWithDeadline(signal=>academyRequest<unknown>(path,body===undefined?"GET":"POST",fetch,canonicalAPGICOrigin,body,signal,headers,"error"),15000),current,freePending!==null);
   if(!result||!current())return;
   setFreePending(null);
   try{await loadLearning(result);}catch(error){if(current()){if(academyAuthorityRejected(error,true)){invalidateIdentity();return;}setStatus("Зачисление подтверждено. Откройте курс в разделе «Мои обучения» позже.");}}
  }catch(error){
   if(!current())return;
   const code=(error as {status?:number})?.status;
   if(code===401||code===403){invalidateIdentity();return;}
   if(!(error instanceof FreeEnrollmentUnconfirmed))setFreePending(null);
   if(code===409||code===402){await loadCatalog("",[],current);if(current())setStatus("Условия или версия курса изменились. Выберите актуальную версию повторно.");}
   else throw error;
  }
 }
 async function loadCatalog(after:string,previous:string[],current:()=>boolean,query=catalogSearch){
  const term=normalizeAcademyCatalogQuery(query);
  setCourses([]);setCatalogNext("");setCatalogPrevious([]);setVerifiedCourseIDs([]);
  const [data,access]=await Promise.all([
   readAcademyCatalogPage<NativeAcademyCourse>(path=>academyReadWithDeadline(signal=>academyRequest<unknown>(path,"GET",fetch,canonicalAPGICOrigin,undefined,signal),15000),{after:after||undefined,query:term||undefined}),
   academyOptional(academyReadWithDeadline(signal=>academyRequest<{course_ids:string[]}>("/v1/academy/me/course-access","GET",fetch,canonicalAPGICOrigin,undefined,signal),15000),{course_ids:[] as string[]})
  ]);
  if(!current())return;
  catalogAfter.current=after;setCatalogSearch(term);setCatalogPrevious(previous);setCatalogNext(data.next_cursor??"");setCourses(data.courses);setVerifiedCourseIDs(access.course_ids);
  setStatus(data.courses.length?"Выберите курс.":term?"По вашему запросу курсы не найдены.":"Опубликованных курсов нет.");
 }
 type LearningProjection=Awaited<ReturnType<typeof readLearning>>;
 const applyLearning=useCallback((projection:LearningProjection)=>{
  const {enrolled,enrollments:current,lessons:data,history,review,groups}=projection;
  if(projection.owner)enrollmentOwner.current=projection.owner;setEnrollments(existing=>academyMergeExactEnrollment(existing,current));setEnrollmentProgress(projection.progress);setSelected(enrolled);setLessons(data);setAttempts(history.items);setAttemptHistoryUnavailable(!history.ok);
  setAppeals(review.items);setAppealsUnavailable(!review.ok);setCohorts(groups.items);setCohortNext(groups.nextCursor??"");setCohortPrevious([]);cohortCursor.current="";setCertificate(null);
  setStatus(history.ok&&review.ok&&groups.ok?"Ваш прогресс синхронизируется с APGIC.":"Уроки доступны. Дополнительные сведения временно недоступны.");
 },[]);
 const assessmentRequest=(path:string,body:unknown|undefined,owner:string)=>academyReadWithDeadline(signal=>academyRequest<unknown>(path,body===undefined?"GET":"POST",fetch,canonicalAPGICOrigin,body,signal,{"X-Academy-Identity":owner}),15000);
 async function changeCohortPage(item:NativeAcademyEnrollment,after:string,previous:string[]){
  const owner=enrollmentOwner.current,epoch=projectionEpoch.current;if(!owner||assessmentLock.current)return;
  assessmentLock.current=true;
  try{const page=await readAcademyCohortPage(assessmentRequest,{owner,enrollment:item.id,version:item.version_id},after);
   if(epoch===projectionEpoch.current&&owner===enrollmentOwner.current&&AppState.currentState==="active"){setCohorts(page.cohorts);setCohortNext(page.next_cursor??"");setCohortPrevious(previous);cohortCursor.current=after;}
  }catch(error){if(epoch===projectionEpoch.current){if(academyAuthorityRejected(error,true))closeChangedLearning(error);else setStatus("Не удалось подтвердить следующую страницу потоков.");}}
  finally{assessmentLock.current=false;}
 }
 async function joinExactCohort(item:NativeAcademyEnrollment,id:string){
  const owner=enrollmentOwner.current,epoch=projectionEpoch.current;if(!owner||assessmentLock.current)return;
  const readOnly=cohortPending.includes(id);assessmentLock.current=true;setCohortPending(old=>old.includes(id)?old:[...old,id]);
  try{const row=await confirmAcademyCohortJoin(assessmentRequest,{owner,enrollment:item.id,version:item.version_id},id,readOnly);
   if(epoch===projectionEpoch.current&&owner===enrollmentOwner.current&&AppState.currentState==="active"){setCohorts(old=>old.map(h=>h.id===id?row:h));setCohortPending(old=>old.filter(x=>x!==id));setStatus(row.is_member?"Вы записаны в учебный поток.":"Запись в поток не подтверждена сервером.");}
  }catch(error){if(epoch===projectionEpoch.current){if(academyAuthorityRejected(error,true))closeChangedLearning(error);else setStatus("Запись в поток ещё не подтверждена. Проверьте её без повторной записи.");}}
  finally{assessmentLock.current=false;}
 }
 function mergeAssessment(snapshot:AssessmentSnapshot){
  setAssessmentExact(previous=>({...previous,[snapshot.lesson_id]:snapshot}));
  setAttempts(previous=>[...previous.filter(a=>a.lesson_id!==snapshot.lesson_id),...snapshot.attempts]);
  const ids=new Set(snapshot.attempts.map(a=>a.id));setAppeals(previous=>[...previous.filter(a=>!ids.has(a.attempt_id)),...snapshot.appeals]);
 }
 function exactAssessment(item:NativeAcademyEnrollment,lesson:string){
  const value=assessmentExact[lesson];return value&&value.identity_id===enrollmentOwner.current&&value.enrollment_id===item.id?value:undefined;
 }
 async function refreshAssessment(item:NativeAcademyEnrollment,lesson:string){
  const epoch=projectionEpoch.current,owner=enrollmentOwner.current;if(!owner||assessmentLock.current)return;
  assessmentLock.current=true;
  try{const snapshot=await readAssessment(assessmentRequest,owner,item.id,lesson);
   if(epoch===projectionEpoch.current&&owner===enrollmentOwner.current&&AppState.currentState==="active")mergeAssessment(snapshot);
  }catch(error){if(epoch===projectionEpoch.current){if(academyAuthorityRejected(error,true))closeChangedLearning(error);else setStatus("Не удалось подтвердить историю задания.");}}
  finally{assessmentLock.current=false;}
 }
 async function submitExactAssessment(item:NativeAcademyEnrollment,lesson:string){
  if(assessmentLock.current)return;const snapshot=exactAssessment(item,lesson),owner=enrollmentOwner.current;
  if(!snapshot||!owner)return;
  const epoch=projectionEpoch.current,current=()=>epoch===projectionEpoch.current&&owner===enrollmentOwner.current&&AppState.currentState==="active";
  let intent=assessmentPending[lesson];
  try{if(!intent||intent.owner!==owner||intent.enrollment!==item.id)intent=createAssessmentIntent(snapshot,assessmentAnswers[lesson]||"");}
  catch(error){setStatus(error instanceof Error?error.message:"Новая попытка недоступна.");return;}
  setAssessmentPending(previous=>({...previous,[lesson]:intent}));setAssessmentConflicts(previous=>({...previous,[lesson]:false}));assessmentLock.current=true;
  try{
   const result=await confirmAssessment(assessmentRequest,intent);if(!current())return;mergeAssessment(result.snapshot);
   setAssessmentPending(previous=>{const next={...previous};delete next[lesson];return next;});setAssessmentAnswers(previous=>({...previous,[lesson]:""}));
   setStatus(result.confirmed.result==="PENDING"?"Работа отправлена на проверку.":result.confirmed.result==="FAILED"?"Предыдущая попытка найдена. Она уже проверена и не зачтена.":"Предыдущая попытка найдена и зачтена.");
  }catch(error){if(!current())return;if(academyAuthorityRejected(error,true))closeChangedLearning(error);else if((error as {status?:number})?.status===409){setAssessmentConflicts(previous=>({...previous,[lesson]:true}));setStatus("Сервер отклонил повтор. Проверьте конфликт и точный номер попытки, прежде чем начинать новую.");}else setStatus("Отправка не подтверждена. Повторите подтверждение той же попытки, не создавая новую.");}
  finally{assessmentLock.current=false;}
 }
 async function resolveAssessmentConflict(item:NativeAcademyEnrollment,lesson:string){
  const owner=enrollmentOwner.current,intent=assessmentPending[lesson];
  if(!owner||!intent||intent.owner!==owner||intent.enrollment!==item.id||!assessmentConflicts[lesson]||assessmentLock.current)return;
  const epoch=projectionEpoch.current,current=()=>epoch===projectionEpoch.current&&owner===enrollmentOwner.current&&AppState.currentState==="active";
  assessmentLock.current=true;
  try{const result=await reconcileAssessmentConflict(assessmentRequest,intent);if(!current())return;mergeAssessment(result.snapshot);
   if(!result.occupied){setStatus("Эта попытка пока не найдена. Повторная отправка не выполнялась.");return;}
   setAssessmentPending(previous=>{const next={...previous};delete next[lesson];return next;});
   setAssessmentConflicts(previous=>({...previous,[lesson]:false}));setAssessmentAnswers(previous=>({...previous,[lesson]:""}));
   setStatus("Номер попытки уже занят. Ваш повтор не подтверждён как та же работа; новая попытка не создана. Проверьте результат перед отдельной новой отправкой.");
  }catch(error){if(current()){if(academyAuthorityRejected(error,true))closeChangedLearning(error);else setStatus("Конфликт не подтверждён. Новая попытка не создана.");}}
  finally{assessmentLock.current=false;}
 }
 async function submitExactAppeal(item:NativeAcademyEnrollment,lesson:string,attempt:string,reason:string){
  const snapshot=exactAssessment(item,lesson),owner=enrollmentOwner.current,epoch=projectionEpoch.current;
  if(!snapshot||!owner||assessmentLock.current)return;assessmentLock.current=true;
  try{const result=await confirmAssessmentAppeal(assessmentRequest,snapshot,attempt,reason);
   if(epoch===projectionEpoch.current&&owner===enrollmentOwner.current&&AppState.currentState==="active"){mergeAssessment(result.snapshot);setStatus("Апелляция подана.");}
  }catch(error){if(epoch===projectionEpoch.current){if(academyAuthorityRejected(error,true))closeChangedLearning(error);else setStatus("Апелляция ещё не подтверждена. Проверьте историю задания.");}}
  finally{assessmentLock.current=false;}
 }
 const loadLearning=useCallback(async(e:NativeAcademyEnrollment)=>{
  const epoch=++projectionEpoch.current;
  setPreview(null);clearLearning();
  if(!academyEnrollmentIsActive(e))throw new Error("Доступ к обучению не подтверждён. Обновите список курсов.");
  try{
   const projection=await readLearning(e);
   if(epoch!==projectionEpoch.current||AppState.currentState!=="active")return;
   applyLearning(projection);
   if(projection.enrolled.state==="COMPLETED"){
    try{
     const credential=await readExactCertificate(e.id,projection.owner);
     if(epoch!==projectionEpoch.current||AppState.currentState!=="active")return;
     const verified=academyCompletionCertificate(e,projection,credential);
     setCertificate(verified);
     if(!verified)setStatus("Действующий сертификат завершённого курса пока не подтверждён. Проверьте историю сертификатов.");
    }catch(error){
     if(epoch!==projectionEpoch.current||AppState.currentState!=="active")return;
     if(academySessionRejected(error))throw error;
     setStatus("Не удалось подтвердить сертификат. Повторите проверку, не завершая курс повторно.");
    }
   }
  }catch(error){
   if(epoch!==projectionEpoch.current||AppState.currentState!=="active")return;
   closeChangedLearning(error);throw error;
  }
 },[clearLearning,readLearning,applyLearning,readExactCertificate,closeChangedLearning]);
 async function openPurchase(row:BankHistory["orders"][number],current:()=>boolean){
  const owner=purchasesIdentity.current;
  if(!owner||purchases?.identity_id!==owner)throw new AcademyAccessError(403,"Сессия изменена.");
  const enrollment=await openNativePurchasedCourse(purchaseRequest,row.order_id,row.course_id,owner,current);
  if(!enrollment||!current())return;
  if((enrollmentOwner.current&&enrollmentOwner.current!==owner)||(certificateOwner.current&&certificateOwner.current!==owner)){
   invalidateIdentity();return;
  }
  enrollmentOwner.current=owner;
  await loadLearning(enrollment);
 }
 const mutateLearning=async<T,>(
  enrolled:NativeAcademyEnrollment,write:(signal:AbortSignal)=>Promise<T>,
  onConfirmed:(value:T,projection:LearningProjection)=>void,
  rejected?:(error:unknown,projection:LearningProjection)=>void,
 )=>{
  const epoch=projectionEpoch.current;
  const current=()=>epoch===projectionEpoch.current&&AppState.currentState==="active";
  try{
   const result=await academyMutationReadback(current,write,()=>readLearning(enrolled));
   if(!result||!current())return;
   applyLearning(result.projection);
   if("error" in result){
    if(rejected)rejected(result.error,result.projection);
    else setStatus(result.error instanceof Error?result.error.message:"Изменение не подтверждено.");
   }else onConfirmed(result.value,result.projection);
  }catch(error){
   if(!current())return;
   // An unverified readback must not leave the previous private lesson
   // projection visible. A business rejection with valid readback is handled
   // above without closing legitimate access.
   closeChangedLearning(error);throw error;
  }
 };
 const completeLesson=async(enrolled:NativeAcademyEnrollment,lesson:NativeAcademyLesson)=>{
  const owner=enrollmentOwner.current;if(!owner||!(lesson.kind==="READING"||lesson.kind==="VIDEO"))return;
  const epoch=projectionEpoch.current,current=()=>epoch===projectionEpoch.current&&AppState.currentState==="active";
  try{
   const result=await confirmAcademyLesson(owner,enrolled,{id:lesson.id,kind:lesson.kind},current,()=>readLearning(enrolled),(path,expected)=>academyReadWithDeadline(signal=>academyRequest<unknown>(path,"POST",fetch,canonicalAPGICOrigin,undefined,signal,{"X-Academy-Identity":expected},"error"),15000));
   if(!result||!current())return;
   applyLearning(result.projection);
   setStatus(result.confirmed?(lesson.kind==="VIDEO"?"Изучение видеоматериалов подтверждено.":"Чтение подтверждено."):"Завершение урока ещё не подтверждено сервером.");
  }catch(error){if(current()){closeChangedLearning(error);throw error;}}
 };
 const finishCourse=async(enrolled:NativeAcademyEnrollment,readOnly=false)=>{
  if(!enrollmentOwner.current)return;
  const epoch=projectionEpoch.current;
  const current=()=>epoch===projectionEpoch.current&&AppState.currentState==="active";
  setCertificate(null);
  try{
   if(readOnly){
    const readback=await readLearning(enrolled);
    if(!current())return;
    const value=await readExactCertificate(enrolled.id,readback.owner);
    if(!current())return;
    const verified=academyCompletionCertificate(enrolled,readback,value);
    applyLearning(readback);setCertificate(verified);
    setStatus(verified?"Сертификат подтверждён в APGIC.":"Действующий сертификат пока не подтверждён. Проверьте историю сертификатов.");
   }else{
    const result=await academyFinishWithReadback(enrolled,current,
     ()=>academyReadWithDeadline(signal=>academyRequest<unknown>(
      academyConfirmedCompletionPath(enrolled.id),"POST",fetch,canonicalAPGICOrigin,undefined,signal,{"X-Academy-Identity":enrollmentOwner.current??""},"error"),15000),
     ()=>readLearning(enrolled),()=>readExactCertificate(enrolled.id));
    if(!result||!current())return;
    applyLearning(result.projection);setCertificate(result.certificate);
    const verified=result.certificate;
    setStatus(verified?(result.recovered?"Сохранённое завершение найдено. Сертификат подтверждён без повторного выпуска.":"Курс завершён, сертификат подтверждён в APGIC."):
     "Завершение курса ещё не подтверждено сервером. Проверьте прогресс и сертификат.");
   }
  }catch(error){
   if(!current())return;
   // An unverified enrollment readback cannot leave protected content visible.
   if(error instanceof AcademyEnrollmentChanged||academyAuthorityRejected(error,true))closeChangedLearning(error);
   else {clearLearning();setStatus("Не удалось подтвердить завершение курса. Откройте курс снова; сертификаты доступны отдельно.");}
  }
 };
 const reviewing=reviewQueue!==null&&!reviewPending;
 useEffect(()=>{
  if(!reviewing||busy)return;
  const epoch=actionEpoch.current;
  const current=()=>epoch===actionEpoch.current&&AppState.currentState==="active";
  return watchAcademyReviewQueue(async signal=>{
   const expected=reviewOwner.current,cursor=reviewAfter.current;const queue=requireAcademyReviewQueue(await nativeResumeRead(academyReviewQueuePagePath(cursor),expected?{"X-Academy-Identity":expected}:undefined,signal),expected,cursor);
   if(!current()||signal.aborted)throw Error("ACADEMY_REVIEW_CONTEXT_CHANGED");
   if(queue.identity_id&&[authorOwner.current,enrollmentOwner.current].some(old=>old&&old!==queue.identity_id))throw Object.assign(Error("Сессия автора изменена."),{status:403});
   reviewOwner.current=queue.identity_id;setReviewNext(queue.next_cursor??"");return queue;
  },current,
   items=>{
    setReviewQueue(items);
    if(reviewDraft&&!items.some(item=>item.attempt_id===reviewDraft.attempt_id)){
     setReviewDraft(null);setReviewEvidence("");setReviewScore("");
    }
   },error=>{
    if(academySessionRejected(error)||(error as {status?:number})?.status===403){invalidateIdentity();return;}
    clearReview();setStatus("Очередь проверки работ больше не подтверждена.");
   });
 },[reviewing,reviewDraft,busy,clearReview,invalidateIdentity]);
 const loadReviewQueue=async(current:()=>boolean,after=reviewAfter.current,previous=reviewPrevious)=>{
  try{
   const expected=reviewOwner.current;
   const data=requireAcademyReviewQueue(await academyReadWithDeadline(signal=>nativeResumeRead(academyReviewQueuePagePath(after),expected?{"X-Academy-Identity":expected}:undefined,signal),5000),expected,after);
   if(!current())return;
   if(data.identity_id&&[authorOwner.current,enrollmentOwner.current].some(old=>old&&old!==data.identity_id)){invalidateIdentity();return;}
   reviewOwner.current=data.identity_id;reviewAfter.current=after;setReviewPrevious(previous);setReviewNext(data.next_cursor??"");setReviewQueue(data.attempts);
  }catch(error){if(current()){if((error as {status?:number})?.status===403){invalidateIdentity();return;}clearReview();}throw error;}
 };
 const submitReview=async(current:()=>boolean)=>{
  const decision=reviewPending??(reviewDraft&&academyReviewDecision(reviewDraft,Number(reviewScore),reviewEvidence));
  const owner=reviewOwner.current,readOnly=reviewPending!==null;
  if(!decision||!owner)throw Error("Подтвердите текущую очередь автора заново.");
  setReviewPending(decision);setReviewDraft(null);setReviewNext("");setReviewQueue(null);
  try{
   await confirmAcademyGrade((path,body,expected,signal)=>academyRequest<unknown>(path,body===undefined?"GET":"POST",fetch,canonicalAPGICOrigin,body,signal,expected?{"X-Academy-Identity":expected}:undefined,"error"),decision,owner,()=>current()&&reviewOwner.current===owner,readOnly);
   if(!current()||reviewOwner.current!==owner)return;
   setReviewPending(null);setReviewDraft(null);setReviewScore("");setReviewEvidence("");
   try{await loadReviewQueue(current);}catch(error){if(current())setStatus("Оценка подтверждена сервером. Не удалось обновить очередь; откройте её заново.");return;}
   if(current()&&reviewOwner.current===owner)setStatus("Оценка подтверждена сервером.");
  }catch(error){
   if(!current())return;
   if((error as {status?:number})?.status===403){invalidateIdentity();return;}
   if([400,401,402,404,409,422].includes((error as {status:number})?.status)){clearReview();throw error;}
   setReviewDraft(null);setReviewQueue(null);
   setStatus("Ответ не подтверждён. Проверьте то же решение только чтением, без повторной записи.");
  }
 };
 async function loadAuthorPage(after:string,previous:string[]){
  const epoch=++projectionEpoch.current;setPreview(null);clearLearning();
  const owner=authorOwner.current;
  if(after&&!owner)throw Error("Владелец авторских курсов не подтверждён.");
  const data=requireAcademyAuthorCoursePage<NativeAuthorCourse>(await nativeResumeRead(academyAuthorCoursePagePath(after),owner?{"X-Academy-Identity":owner}:undefined),owner);
  if(epoch!==projectionEpoch.current||AppState.currentState!=="active")return;
  if(enrollmentOwner.current&&data.identity_id&&enrollmentOwner.current!==data.identity_id){invalidateIdentity();return;}
  authorOwner.current=data.identity_id;authorAfter.current=after;setAuthorNext(data.next_cursor??"");setAuthorPrevious(previous);setOwnedCourses(data.courses);
  setStatus(data.courses.length?"Выберите собственный курс для просмотра.":"У вас пока нет авторских курсов.");
 }
 return <View style={{gap:12,marginTop:16,padding:16,borderWidth:1,borderRadius:14}}
  accessibilityLabel="APGIC Academy">
  <Text style={{fontSize:22,fontWeight:"700"}}>Курсы и обучение</Text>
  <Text>Один учебный профиль на iOS, Android и Web. Сертификат не равен квалификации.</Text>
  <NativeAcademyAppealReview key={`appeal-review:${appealReviewGeneration}`} request={appealReviewRequest}/>
  <NativeAcademyEducationalOutcomes key={`grade-outcomes:${appealReviewGeneration}`} kind="GRADE" request={educationalOutcomeRequest}/>
  <NativeAcademyEducationalOutcomes key={`appeal-outcomes:${appealReviewGeneration}`} kind="APPEAL" request={educationalOutcomeRequest}/>
  <Text accessibilityRole="alert">{status}</Text>
  <NativeAcademyLearningNotifications key={`learning-notices:${appealReviewGeneration}`} baseURL={canonicalAPGICOrigin}/>

  <Pressable accessibilityRole="button" disabled={busy||reviewPending!==null}
   onPress={()=>void act(loadReviewQueue)}><Text>Проверка работ преподавателем</Text></Pressable>
  {(reviewQueue!==null||reviewPending!==null)&&<View accessibilityLabel="Проверка работ" style={{gap:10}}>
   <Pressable accessibilityRole="button" disabled={busy||reviewPending!==null} onPress={clearReview}><Text>Закрыть проверку работ</Text></Pressable>
   {reviewQueue?.length===0&&<Text>Работ на проверку пока нет.</Text>}
   {reviewQueue?.map(item=><View key={item.attempt_id} style={{gap:4}}>
    <Text>{item.course_title} — {item.lesson_title}</Text>
    <Text>Попытка {item.attempt_no} · порог {item.passing_score}/100 · рубрика {item.rubric_version}</Text>
    <Text>{item.response_text}</Text>
    <Pressable accessibilityRole="button" disabled={busy||reviewPending!==null||!reviewOwner.current}
     onPress={()=>{setReviewDraft(item);setReviewScore(String(item.passing_score));setReviewEvidence("");}}><Text>Проверить эту работу</Text></Pressable>
   </View>)}
   {reviewPrevious.length>0&&<Pressable accessibilityRole="button" disabled={busy||reviewPending!==null} onPress={()=>void act(async current=>{setReviewDraft(null);setReviewEvidence("");setReviewScore("");await loadReviewQueue(current,reviewPrevious.at(-1)??"",reviewPrevious.slice(0,-1));})}><Text>Предыдущие работы</Text></Pressable>}
   {reviewNext&&<Pressable accessibilityRole="button" disabled={busy||reviewPending!==null} onPress={()=>void act(async current=>{setReviewDraft(null);setReviewEvidence("");setReviewScore("");await loadReviewQueue(current,reviewNext,[...reviewPrevious,reviewAfter.current]);})}><Text>Следующие работы</Text></Pressable>}
   {reviewDraft&&!reviewPending&&<View style={{gap:6}}>
    <Text>Решение по работе: {reviewDraft.course_title} — {reviewDraft.lesson_title}</Text>
    <TextInput accessibilityLabel="Оценка от 0 до 100" keyboardType="number-pad" value={reviewScore} onChangeText={setReviewScore} editable={!busy}/>
    <TextInput accessibilityLabel="Основание решения" value={reviewEvidence} onChangeText={setReviewEvidence} editable={!busy}/>
    <Pressable accessibilityRole="button" disabled={busy||!reviewScore.trim()||!reviewEvidence.trim()}
     onPress={()=>void act(submitReview)}><Text>Зафиксировать оценку</Text></Pressable>
   </View>}
   {reviewPending&&<><Pressable accessibilityRole="button" disabled={busy}
     onPress={()=>void act(submitReview)}><Text>Проверить то же решение</Text></Pressable>
     <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{clearReview();void act(loadReviewQueue);}}><Text>Вернуться к актуальной очереди</Text></Pressable></>}
  </View>}
  <Pressable accessibilityRole="button" disabled={busy}
   onPress={()=>void act(()=>loadAuthorPage("",[]))} style={{minHeight:48,borderWidth:1,borderRadius:9,padding:12}}>
   <Text>Мои курсы (автор)</Text>
  </Pressable>
  {ownedCourses.map(course=><View key={course.id+":"+course.version_id} style={{gap:6,padding:8}}>
   <Text style={{fontWeight:"700"}}>{course.title} · версия {course.version_no}</Text>
   <Pressable accessibilityRole="button" disabled={busy} style={{minHeight:48,justifyContent:"center"}}
    onPress={()=>void act(async()=>{
     const epoch=++projectionEpoch.current;setPreview(null);clearLearning();
     const owner=authorOwner.current;
     const current=owner?requireAcademyAuthorCoursePage<NativeAuthorCourse>(await nativeResumeRead(academyAuthorCoursePagePath("",course.id),{"X-Academy-Identity":owner}),owner,course.id).courses[0]:course;
     if(current.version_id!==course.version_id)throw Error("Версия курса изменилась. Откройте список снова.");
     const outline=await academyRequest<NativeAuthorOutline>(`/v1/academy/courses/${encodeURIComponent(course.id)}/versions/${encodeURIComponent(course.version_id)}/outline`);
     if(!academyAuthorOutlineIsValid(course.version_id,outline))throw new Error("Не удалось подтвердить версию курса.");
     if(epoch!==projectionEpoch.current||AppState.currentState!=="active")return;
     setPreviewIndex(0);setPreview({course,outline});setStatus("Предпросмотр автора. Учебный прогресс не записывается.");
    })}><Text>{course.state==="PUBLISHED"?"Посмотреть курс":"Предпросмотр"}</Text></Pressable>
  </View>)}
  {(authorPrevious.length>0||authorNext)&&<View accessibilityLabel="Страницы авторских курсов">
   <Pressable accessibilityRole="button" disabled={busy||!authorPrevious.length}
    onPress={()=>void act(()=>loadAuthorPage(authorPrevious.at(-1)??"",authorPrevious.slice(0,-1)))}><Text>← Предыдущие курсы</Text></Pressable>
   <Pressable accessibilityRole="button" disabled={busy||!authorNext}
    onPress={()=>void act(()=>loadAuthorPage(authorNext,[...authorPrevious,authorAfter.current]))}><Text>Следующие курсы →</Text></Pressable>
  </View>}
  {preview&&<View accessibilityLabel="Предпросмотр курса" style={{gap:12,padding:12,borderWidth:1,borderRadius:12}}>
   <Text style={{fontSize:20,fontWeight:"700"}}>{preview.course.title}</Text>
   <Text>{preview.course.description}</Text>
   <Text>Режим автора · версия {preview.course.version_no}. Без покупок и зачислений.</Text>
   <Pressable accessibilityRole="button" onPress={()=>{projectionEpoch.current++;setPreview(null);}}><Text>← Закрыть предпросмотр</Text></Pressable>
   {(()=>{
    const ordered=[...preview.outline.modules].sort((a,b)=>a.ordinal-b.ordinal).flatMap(m=>preview.outline.lessons.filter(l=>l.module_id===m.id).sort((a,b)=>a.ordinal-b.ordinal).map(lesson=>({module:m.title,lesson})));
    const current=ordered[previewIndex];
    if(!current)return <Text>В курсе пока нет уроков.</Text>;
    const {lesson}=current;
    return <View style={{gap:8}}>
     {ordered.map((entry,i)=><Pressable key={entry.lesson.id} accessibilityRole="button" accessibilityState={{selected:i===previewIndex}} onPress={()=>setPreviewIndex(i)}><Text>{entry.module} · {entry.lesson.title}</Text></Pressable>)}
     <Text>Урок {previewIndex+1} из {ordered.length}</Text>
     <Text style={{fontWeight:"700"}}>{lesson.title}</Text>
     {lesson.kind==="READING"&&<Text>{lesson.body}</Text>}
     {lesson.kind==="VIDEO"&&<NativeAcademyLessonVideos key={preview.course.version_id+":"+lesson.id} authorVersionId={preview.course.version_id} lessonId={lesson.id} available={true} requestManifest={nativeVideoManifest}/>}
     {lesson.kind==="ASSESSMENT"&&<View><Text>{lesson.body}</Text><Text>Проходной балл: {lesson.passing_score??"—"}. Ответы в предпросмотре не отправляются.</Text></View>}
     <Pressable accessibilityRole="button" disabled={previewIndex===0} onPress={()=>setPreviewIndex(i=>i-1)}><Text>← Предыдущий урок</Text></Pressable>
     <Pressable accessibilityRole="button" disabled={previewIndex===ordered.length-1} onPress={()=>setPreviewIndex(i=>i+1)}><Text>Следующий урок →</Text></Pressable>
    </View>;
   })()}
  </View>}
  <Pressable accessibilityRole="button" disabled={busy}
   onPress={()=>void act(current=>loadCatalog("",[],current))} style={{minHeight:48,borderWidth:1,borderRadius:9,padding:12}}>
   <Text>Каталог курсов</Text>
  </Pressable>
  <View style={{gap:8}}>
   <TextInput accessibilityLabel="Поиск по названию или описанию курса" value={catalogQuery} maxLength={100} editable={!busy} onChangeText={setCatalogQuery} placeholder="Название или описание" style={{borderWidth:1,borderRadius:9,minHeight:48,padding:8}}/>
   <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(current=>loadCatalog("",[],current,catalogQuery))}><Text>Найти курсы</Text></Pressable>
   {catalogSearch&&<><Text>Результаты поиска: {catalogSearch}</Text><Pressable accessibilityRole="button" disabled={busy} onPress={()=>{setCatalogQuery("");void act(current=>loadCatalog("",[],current,""));}}><Text>Сбросить поиск</Text></Pressable></>}
  </View>
  <Pressable accessibilityRole="button" disabled={busy}
   onPress={()=>void act(async()=>{
    const epoch=projectionEpoch.current;
    try{
     const data=await readNativeAcademyEnrollmentPage<NativeAcademyEnrollment>(nativeResumeRead,"","",enrollmentOwner.current);
     if(epoch!==projectionEpoch.current||AppState.currentState!=="active")return;
     if(!Array.isArray(data.enrollments))throw new Error("Некорректный список зачислений.");
     if(certificateOwner.current&&certificateOwner.current!==data.identity_id){invalidateIdentity();return;}
     setEnrollments(data.enrollments);enrollmentOwner.current=data.identity_id;setEnrollmentNext(data.next_cursor??"");enrollmentAfter.current="";setEnrollmentPrevious([]);
     if(selected&&data.enrollments.some(item=>item.id===selected.id)&&!academyEnrollmentStillActive(selected,data.enrollments)){
      projectionEpoch.current++;clearLearning();setStatus("Доступ к открытому курсу больше не подтверждён.");return;
     }
     setStatus(data.enrollments.length?"Продолжайте обучение.":"Зачислений пока нет.");
    }catch(error){
     if(epoch!==projectionEpoch.current)return;
     projectionEpoch.current++;setEnrollments([]);enrollmentOwner.current=undefined;enrollmentAfter.current="";setEnrollmentNext("");setEnrollmentPrevious([]);clearLearning();throw error;
    }
   })} style={{minHeight:48,borderWidth:1,borderRadius:9,padding:12}}>
   <Text>Мои обучения</Text>
  </Pressable>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(async current=>{
   await openNativeAcademyHistoryExport({baseURL:canonicalAPGICOrigin},current,uri=>Linking.openURL(uri));
  })} style={{minHeight:48,borderWidth:1,borderRadius:9,padding:12}}><Text>Экспорт истории обучения в браузере (может потребоваться вход)</Text></Pressable>
  <Pressable accessibilityRole="button" disabled={busy}
   onPress={()=>void act(async current=>{
    if(await loadCertificatePage("",current))setCertificatePrevious([]);
   })} style={{minHeight:48,borderWidth:1,borderRadius:9,padding:12}}>
   <Text>Мои сертификаты</Text>
  </Pressable>
  {certificates.map(item=><View key={item.id} style={{gap:6,padding:8}}>
   <Text>{item.course_title} · версия {item.course_version} · {item.state==="REVOKED"?"Сертификат отозван":"Сертификат действует"}</Text>
   <Text>Доступ к урокам: {item.learning_access_state==="ACTIVE"?"активен":"отозван"}</Text>
   <Pressable accessibilityRole="link" disabled={busy} onPress={()=>void act(current=>openCertificate(item,current))}><Text>Проверить сертификат</Text></Pressable>
  </View>)}
  {certificatePrevious.length>0&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(async current=>{if(await loadCertificatePage(certificatePrevious.at(-1)??"",current))setCertificatePrevious(stack=>stack.slice(0,-1));})}><Text>Более новые сертификаты</Text></Pressable>}
  {certificateNext&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(async current=>{const before=certificateAfter.current;if(await loadCertificatePage(certificateNext,current))setCertificatePrevious(stack=>[...stack,before]);})}><Text>Более ранние сертификаты</Text></Pressable>}
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(current=>refreshPurchases(current))}><Text>Мои покупки курсов · обновить</Text></Pressable>
  {purchases&&<View accessibilityLabel="Мои покупки курсов" style={{gap:8}}>
   {purchases.orders.length===0?<Text>Покупок пока нет.</Text>:purchases.orders.map(row=><View key={row.order_id} style={{gap:6}}>
    <Text>{row.course_title} · {(row.amount_minor/100).toLocaleString("ru-RU")} ₽</Text>
    <Text>{bankOrderLabel(row)}</Text>
    {bankFiscalReceiptLabel(row)?<Text>{bankFiscalReceiptLabel(row)}</Text>:null}
    {row.notices&&<View accessibilityLabel="Уведомления по покупке" style={{gap:4}}><Text>Уведомления по покупке ({row.notices.length})</Text>
     {row.notices.length===0?<Text>Записей уведомлений нет.</Text>:row.notices.map(n=><View key={n.id}><Text>{academyBankNoticeLabels[n.purpose]}</Text><Text>{new Date(n.created_at).toLocaleString("ru-RU")}</Text><Text>{academyBankNoticeDeliveryLabel}</Text></View>)}
    </View>}
    {row.next_action==="OPEN_COURSE"?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(current=>openPurchase(row,current))}><Text>Открыть купленный курс</Text></Pressable>:null}
    {row.next_action==="CONTINUE_CHECKOUT"?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(current=>purchase(row.course_id,false,current,row.order_id))}><Text>Продолжить оплату</Text></Pressable>:null}
    <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(current=>purchase(row.course_id,true,current,row.order_id))}><Text>Проверить состояние покупки</Text></Pressable>
   </View>)}
   {purchases.next_cursor?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(current=>refreshPurchases(current,purchases.next_cursor))}><Text>Предыдущие покупки</Text></Pressable>:null}
  </View>}
  {freePending&&<View><Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(current=>startFreeEnrollment(current))}><Text>Проверить зачисление</Text></Pressable><Pressable accessibilityRole="button" disabled={busy} onPress={()=>{setFreePending(null);setStatus("Откройте раздел «Мои обучения» и проверьте созданное зачисление.");}}><Text>Закрыть проверку</Text></Pressable></View>}
  {courses.map(course=><View key={course.id} style={{gap:6,padding:8}}>
   <Text style={{fontWeight:"700"}}>{course.title}</Text>
   <Text>{course.description}</Text>
   <Text>Версия {course.version_no}</Text>
   {course.access_mode==="FREE"?<Pressable accessibilityRole="button" disabled={busy||freePending!==null} onPress={()=>void act(current=>startFreeEnrollment(current,course))}><Text>Начать бесплатно</Text></Pressable>:
    academyCanRequestEnrollment(course,verifiedCourseIDs)?<Pressable accessibilityRole="button" disabled={busy} style={{minHeight:48,justifyContent:"center"}}
    onPress={()=>void act(async current=>{
     const purchaseRow=purchases?.orders.find(row=>row.course_id===course.id&&row.next_action==="OPEN_COURSE");
     if(purchaseRow&&course.access_mode!=="FREE"){await openPurchase(purchaseRow,current);return;}
     const epoch=projectionEpoch.current;
     const e=await academyRequest<NativeAcademyEnrollment>(
      `/v1/academy/courses/${encodeURIComponent(course.id)}/enroll`,"POST");
     if(epoch===projectionEpoch.current&&AppState.currentState==="active")await loadLearning(e);
    })}><Text>Открыть по подтверждённому праву</Text></Pressable>:
    course.access_mode==="PAID"&&course.currency==="RUB"&&Number.isSafeInteger(course.price_minor)&&course.price_minor! > 0?<View style={{gap:8}}>
      <Text>{(course.price_minor!/100).toLocaleString("ru-RU")} ₽</Text>
      <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(current=>purchase(course.id,false,current))}><Text>Оплатить или восстановить заказ</Text></Pressable>
      <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(current=>purchase(course.id,true,current))}><Text>Проверить оплату</Text></Pressable>
    </View>:<Text>Для записи нужна подтверждённая покупка через Commerce. Доступ пока не подтверждён.</Text>}
  </View>)}
  {catalogPrevious.length>0&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(current=>loadCatalog(catalogPrevious.at(-1)??"",catalogPrevious.slice(0,-1),current))}><Text>Предыдущие страницы каталога</Text></Pressable>}
  {catalogNext&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(current=>loadCatalog(catalogNext,[...catalogPrevious,catalogAfter.current],current))}><Text>Следующие курсы каталога</Text></Pressable>}
  {enrollments.map(item=><Pressable key={item.id} accessibilityRole="button" disabled={busy||!academyEnrollmentIsActive(item)}
   style={{minHeight:48,justifyContent:"center"}}
   onPress={()=>void act(()=>loadLearning(item))}>
   <Text>{item.access_state==="REVOKED"?"Доступ отозван":"Продолжить"} {item.course_title||"Курс"} · версия {item.version_no??"—"} · {item.state}</Text>
  </Pressable>)}
  {enrollmentPrevious.length>0&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(async current=>{const owner=enrollmentOwner.current;if(!owner)return;const after=enrollmentPrevious.at(-1)??"";const page=await readNativeAcademyEnrollmentPage<NativeAcademyEnrollment>(nativeResumeRead,after,"",owner).catch(error=>{if(current())invalidateIdentity();throw error;});if(!current())return;setEnrollments(page.enrollments);setEnrollmentNext(page.next_cursor??"");enrollmentAfter.current=after;setEnrollmentPrevious(stack=>stack.slice(0,-1));})}><Text>Более новые обучения</Text></Pressable>}
  {enrollmentNext&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(async current=>{const owner=enrollmentOwner.current;if(!owner)return;const after=enrollmentNext,before=enrollmentAfter.current;const page=await readNativeAcademyEnrollmentPage<NativeAcademyEnrollment>(nativeResumeRead,after,"",owner).catch(error=>{if(current())invalidateIdentity();throw error;});if(!current())return;setEnrollments(page.enrollments);setEnrollmentNext(page.next_cursor??"");enrollmentAfter.current=after;setEnrollmentPrevious(stack=>[...stack,before]);})}><Text>Более ранние обучения</Text></Pressable>}
  {selected&&<View style={{gap:12}}>
   {attemptHistoryUnavailable&&<Text accessibilityRole="alert">История заданий временно недоступна. Чтение доступно; отправка задания и апелляции заблокированы до проверки.</Text>}
   <Text style={{fontWeight:"700"}}>Учебные потоки</Text>
   {cohorts.length===0&&<Text>Для этой версии курса потоки не объявлены.</Text>}
   {cohorts.map(cohort=><View key={cohort.id} style={{gap:5}}>
    <Text>{cohort.label} · {cohort.members} из {cohort.capacity} мест</Text>
    {academyCohortPrerequisiteLabels(cohort).length>0&&<View><Text>Для записи в поток завершите предварительные курсы:</Text>{academyCohortPrerequisiteLabels(cohort).map((label,i)=><Text key={cohort.unmet_prerequisites![i].version_id}>{label}</Text>)}</View>}
    {cohort.is_member?<Text>Вы уже записаны</Text>:<Pressable accessibilityRole="button"
     disabled={busy||!cohortPending.includes(cohort.id)&&!academyCohortCanJoin(cohort)}
     onPress={()=>void act(async()=>joinExactCohort(selected,cohort.id))}><Text>{cohortPending.includes(cohort.id)?"Проверить запись в поток":"Записаться в поток"}</Text></Pressable>}
   </View>)}
   {cohortPrevious.length>0&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(async()=>changeCohortPage(selected,cohortPrevious.at(-1)??"",cohortPrevious.slice(0,-1)))}><Text>Предыдущие потоки</Text></Pressable>}
   {cohortNext&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(async()=>changeCohortPage(selected,cohortNext,[...cohortPrevious,cohortCursor.current]))}><Text>Следующие потоки</Text></Pressable>}
   {lessons.map(lesson=><View key={lesson.id} style={{gap:8}}>
    <Text style={{fontWeight:"700"}}>{lesson.title}{lesson.completed?" ✓":""}{enrollmentProgress?.next_lesson_id===lesson.id?" · следующий доступный урок":""}</Text>
    {lesson.available===false&&<Text>Урок пока не открыт или его срок завершился.</Text>}
    {lesson.kind==="READING"&&lesson.available!==false&&<Text>{lesson.body}</Text>}
    {lesson.kind==="VIDEO"&&<NativeAcademyLessonVideos key={`${selected.id}:${lesson.id}`} enrollmentId={selected.id} lessonId={lesson.id} available={lesson.available!==false&&selected.state!=="REVOKED"&&selected.access_state!=="REVOKED"} requestManifest={nativeVideoManifest}/>}
    {lesson.kind==="ASSESSMENT"&&(lesson.available!==false||enrollmentOwner.current)&&<View style={{gap:8}}>
      {enrollmentOwner.current&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(()=>refreshAssessment(selected,lesson.id))}><Text>Проверить историю задания</Text></Pressable>}
      {enrollmentOwner.current&&!exactAssessment(selected,lesson.id)&&<Text>Перед отправкой проверьте точную историю задания.</Text>}
      {(!enrollmentOwner.current||exactAssessment(selected,lesson.id))&&<>
      {(exactAssessment(selected,lesson.id)?.attempts??attempts).filter(a=>a.lesson_id===lesson.id).map(a=><Text key={a.id}>Попытка {a.attempt_no}: {a.result==="PENDING"?"Ожидает проверки":a.result==="PASSED"?"Зачтено":"Не зачтено"}{a.score!==undefined?` · оценка ${a.score}`:""}</Text>)}
      {(exactAssessment(selected,lesson.id)?.attempts??attempts).filter(a=>a.lesson_id===lesson.id&&(a.result==="FAILED"||a.result==="PASSED")).map(a=>
       <View key={`appeal-${a.id}`} style={{gap:6}}>
        {(exactAssessment(selected,lesson.id)?.appeals??appeals).some(x=>x.attempt_id===a.id)
         ?<Text>Апелляция: {academyAppealStateLabel((exactAssessment(selected,lesson.id)?.appeals??appeals).find(x=>x.attempt_id===a.id)?.state)}</Text>
         :(!enrollmentOwner.current&&appealsUnavailable)?<Text>История апелляций недоступна. Повторная подача временно заблокирована.</Text>:<>
          <TextInput multiline accessibilityLabel="Причина апелляции"
           value={appealReasons[a.id]||""}
           onChangeText={value=>setAppealReasons(prev=>({...prev,[a.id]:value}))}
           placeholder="Почему требуется независимая проверка?"
           style={{borderWidth:1,borderRadius:8,minHeight:72,padding:8}}/>
          <Pressable accessibilityRole="button" disabled={busy||(!enrollmentOwner.current&&attemptHistoryUnavailable)||(appealReasons[a.id]||"").trim().length<10}
           onPress={()=>void act(async()=>{
            if(enrollmentOwner.current){await submitExactAppeal(selected,lesson.id,a.id,appealReasons[a.id]||"");return;}
            await mutateLearning(selected,signal=>academyRequest(
             `/v1/academy/attempts/${encodeURIComponent(a.id)}/appeals`,"POST",
             fetch,canonicalAPGICOrigin,{reason:appealReasons[a.id]},signal),(_,projection)=>{
             const confirmed=projection.review.ok&&projection.review.items.some(item=>item.attempt_id===a.id);
             if(confirmed)setAppealReasons(prev=>{const next={...prev};delete next[a.id];return next;});
             setStatus(confirmed?"Апелляция подана на независимый пересмотр.":"Апелляция ещё не подтверждена сервером.");
            });
           })}><Text>Подать апелляцию</Text></Pressable>
         </>}
       </View>)}
      {assessmentPending[lesson.id]?.enrollment===selected.id?<>{assessmentConflicts[lesson.id]?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(()=>resolveAssessmentConflict(selected,lesson.id))}><Text>Проверить конфликт попытки</Text></Pressable>:<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(()=>submitExactAssessment(selected,lesson.id))}><Text>Повторить подтверждение той же попытки</Text></Pressable>}</>:<>
      <Text>Письменная работа оценивается преподавателем. Нельзя оценить себя самостоятельно.</Text>
      <TextInput multiline accessibilityLabel="Ответ на письменное задание"
       value={assessmentAnswers[lesson.id]||""} onChangeText={value=>setAssessmentAnswers(prev=>({...prev,[lesson.id]:value}))}
       style={{borderWidth:1,borderRadius:9,minHeight:90,padding:10}}
       placeholder="Напишите ответ"/>
      <Pressable accessibilityRole="button" disabled={busy||selected.state!=="ACTIVE"||lesson.available===false||Boolean(exactAssessment(selected,lesson.id)&&!exactAssessment(selected,lesson.id)?.can_submit)||(!enrollmentOwner.current&&attemptHistoryUnavailable)||!(assessmentAnswers[lesson.id]||"").trim()||(exactAssessment(selected,lesson.id)?.attempts??attempts).some(a=>a.lesson_id===lesson.id&&(a.result==="PENDING"||a.result==="PASSED"))}
       style={{minHeight:48,justifyContent:"center"}}
       onPress={()=>void act(async()=>{
        if(enrollmentOwner.current){await submitExactAssessment(selected,lesson.id);return;}
        await mutateLearning(selected,signal=>academyRequest<{id:string}>(
         `/v1/academy/enrollments/${encodeURIComponent(selected.id)}/assessments/${encodeURIComponent(lesson.id)}/attempts`,
         "POST",fetch,canonicalAPGICOrigin,{response:assessmentAnswers[lesson.id]},signal),(attempt,projection)=>{
         const confirmed=projection.history.ok&&projection.history.items.some(item=>item.id===attempt.id&&item.lesson_id===lesson.id);
         if(confirmed)setAssessmentAnswers(prev=>{const next={...prev};delete next[lesson.id];return next;});
         setStatus(confirmed?`Работа отправлена на проверку: ${attempt.id}`:"Отправка ещё не подтверждена. Обновите историю попыток.");
        });
       })}><Text>Отправить задание на оценку</Text></Pressable>
     </>}
      </>}
     </View>}
    {(lesson.kind==="READING"||lesson.kind==="VIDEO")&&lesson.available!==false&&!lesson.completed&&<View style={{gap:6}}>
     {lesson.kind==="VIDEO"&&<Text>После полного получения всех видео подтвердите изучение. Перемотка сама по себе не засчитывает недоставленные фрагменты.</Text>}
     <Pressable accessibilityRole="button" disabled={busy||!enrollmentOwner.current} style={{minHeight:48,justifyContent:"center"}}
      onPress={()=>void act(()=>completeLesson(selected,lesson))}><Text>{lesson.kind==="VIDEO"?"Подтвердить изучение видео":"Отметить прочитанным"}</Text></Pressable>
     </View>}
   </View>)}
   <Text>Выполнено уроков: {enrollmentProgress?.completed??lessons.filter(lesson=>lesson.completed===true).length} из {enrollmentProgress?.total??lessons.length}.</Text>{enrollmentProgress&&<Text>{academyProgressLabel(enrollmentProgress)}</Text>}
   {enrollmentProgress&&enrollmentProgress.completed!==lessons.filter(lesson=>lesson.completed===true).length&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void act(()=>loadLearning(selected))}><Text>Обновить уроки после изменения прогресса</Text></Pressable>}
   <Pressable accessibilityRole="button" disabled={busy||(selected.state!=="COMPLETED"&&(!lessons.length||!lessons.every(lesson=>lesson.completed===true)))} style={{minHeight:48,justifyContent:"center"}}
    onPress={()=>void act(()=>finishCourse(selected,selected.state==="COMPLETED"))}><Text>{selected.state==="COMPLETED"?"Проверить сертификат":"Завершить курс"}</Text></Pressable>
   {certificate&&<View style={{gap:6}}>
    <Text>Сертификат подтверждён. Профессиональная квалификация не присваивается.</Text>
    <Pressable accessibilityRole="link" disabled={busy} onPress={()=>void act(current=>openCertificate(certificate,current))}><Text>Проверить сертификат обучения</Text></Pressable>
   </View>}
  </View>}
 </View>;
}
