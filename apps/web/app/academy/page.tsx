"use client";

import {useCallback,useEffect,useMemo,useRef,useState,type FormEvent} from "react";
import {freeEnrollmentIntent,confirmFreeEnrollment,FreeEnrollmentUnconfirmed,type FreeEnrollmentIntent} from "../../../../packages/contracts/src/academy-free-enrollment.ts";
import AcademyLearningNotifications from "../../src/academy-learning-notifications";
import AcademyHistoryDownload from "../../src/academy-history-download";
import AcademyAppealReview from "./academy-appeal-review";
import AcademyEducationalOutcomes from "./academy-educational-outcomes";
import CloudMediaEditor from "./cloud-media-editor";
import AcademyLessonVideos from "./academy-lesson-videos";
import {AcademySellerBankHistoryView} from "../../src/academy-seller-bank-history";
import {AcademyPurchaseHistory,bankOrderLabel,readBankHistory,readBankOrderDetail,type BankStatus} from "../../src/academy-purchases";
import {bankPaymentURL,bankUUID,requireBankStatus,confirmPurchasedEnrollment,type BankRedirect} from "../../../../packages/contracts/src/academy-bank-purchase.ts";
import "./academy-workspace.css";
import {academyCertificatePagePath,requireAcademyCertificatePage,requireAcademyOwnedCertificate,academyReadVerificationPath,academyCompletionCertificate,academyEnrollmentCertificatePath,academyConfirmedCompletionPath,academyFinishWithReadback,type AcademyLearnerCertificate} from "../../../../packages/contracts/src/academy-completion.ts";
import {academyEnrollmentPagePath,requireAcademyEnrollmentPage,academyProgressLabel,academyMergeExactEnrollment,requireAcademyCurrentEnrollment,academyConfirmedEnrollmentReplacement,academyChangedEnrollment,AcademyEnrollmentChanged,type EnrollmentProgress} from "../../../../packages/contracts/src/academy-enrollment-resume";
import {readAcademyPublication,confirmAcademyPublication,confirmAcademyOriginalRights,type AcademyPublicationScope} from "../../../../packages/contracts/src/academy-publication";
import AcademyAuthorPrerequisitesEditor from "../../src/academy-author-prerequisites";
import AcademyAuthorLessonPolicyEditor from "../../src/academy-author-lesson-policy";
import {curriculumIntent,confirmCurriculum,type CurriculumIntent,type CurriculumInput} from "../../../../packages/contracts/src/academy-curriculum-request";
import {authorCohortIntent,confirmAuthorCohort,type AuthorCohortIntent} from "../../../../packages/contracts/src/academy-author-cohort";
import {readAcademyCohortPage,requireAcademyCohortPage,confirmAcademyCohortJoin,academyCohortCanJoin,academyCohortPrerequisiteLabels,type AcademyLearnerCohort} from "../../../../packages/contracts/src/academy-cohort-readback.ts";
import {readAssessment,createAssessmentIntent,confirmAssessment,confirmAssessmentAppeal,reconcileAssessmentConflict,type AssessmentSnapshot,type AssessmentIntent} from "../../../../packages/contracts/src/academy-assessment-readback.ts";
import {confirmAcademyGrade,requireAcademyReviewQueue,academyReviewQueuePagePath} from "../../../../packages/contracts/src/academy-review-confirmation";
import {confirmAcademyLesson} from "../../../../packages/contracts/src/academy-lesson-completion";
import {academyCanRequestEnrollment,academyEnrollmentIsActive,academyEnrollmentStillActive,academyAuthorityRejected,readAcademyLearning,watchAcademyEnrollment,academyAuthorOutlineIsValid,watchAcademyAuthorOutline,academyAppealStateLabel,academyReviewDecision,watchAcademyReviewQueue,type AcademyReviewAttempt,type AcademyReviewDecision} from "../../../../packages/contracts/src/academy-access.ts";

import {readAcademyCatalogPage,normalizeAcademyCatalogQuery,type AcademyCatalogSelection} from "../../../../packages/contracts/src/academy-public-catalog";
import {academyAuthorReportPath,requireAcademyAuthorReport,type AcademyAuthorReport} from "../../../../packages/contracts/src/academy-author-report";
import {academyAuthorCoursePagePath,requireAcademyAuthorCoursePage,academyVersionIntent,academyVersionSourceStillCurrent,academyVersionAcknowledgement,academyVersionDraftMatches,type AcademyVersionIntent} from "../../../../packages/contracts/src/academy-author-course-page";
type Course = {id:string;product_id:string;title:string;description:string;state:string;version_id:string;version_no:number;access_mode?:"FREE"|"PAID"|"UNLISTED";price_minor?:number;currency?:string};
type CourseOffer = {course_id:string;access_mode:"FREE"|"PAID";price_minor:number;currency:"RUB";revision:number};
type CommercialPublication={course_id:string;product_id:string;version_id?:string;version_no?:number;offer_revision:number;price_minor:number;currency:"RUB";product_state:"DRAFT"|"PUBLISHED";seller_approved:boolean;can_publish:boolean;blocking_reason?:string};
function commercialPublicationLabel(value:CommercialPublication):string{
 if(value.product_state==="PUBLISHED"&&!value.blocking_reason)return "Платное предложение опубликовано. Банк отдельно проверяется при оплате.";
 if(value.product_state==="PUBLISHED"&&value.blocking_reason==="SELLER_NOT_APPROVED")return "Предложение опубликовано, но подтверждённое подключение продавца к банку недоступно.";
 if(value.can_publish)return "Готово к отдельной коммерческой публикации. До неё платное предложение скрыто от покупателей.";
 switch(value.blocking_reason){
 case "CURRICULUM_NOT_READY":return "Сначала опубликуйте учебную программу с подтверждёнными авторскими правами.";
 case "PAID_OFFER_REQUIRED":return "Сначала сохраните платную цену курса.";
 case "DELIVERY_NOT_READY":return "Публикация продажи недоступна: доставка всех учебных материалов ещё не подтверждена.";
 case "SELLER_NOT_APPROVED":return "Для коммерческой публикации нужно подтверждённое оператором подключение продавца к банку.";
 case "PRODUCT_SCOPE_INACTIVE":return "Коммерческая деятельность этого товара недоступна.";
 case "PRODUCT_OWNER_UNSUPPORTED":return "Публикацию товара выполняет его действующий владелец в существующем кабинете.";
 default:return "Коммерческая публикация пока недоступна.";
 }
}
function validCommercialPublication(value:CommercialPublication,course:{id:string;product_id:string}):boolean{
 return Boolean(value&&value.course_id===course.id&&value.product_id===course.product_id&&["DRAFT","PUBLISHED"].includes(value.product_state)&&
  typeof value.seller_approved==="boolean"&&typeof value.can_publish==="boolean"&&Number.isSafeInteger(value.offer_revision)&&value.offer_revision>=0&&Number.isSafeInteger(value.price_minor)&&value.price_minor>=0&&value.currency==="RUB"&&
  (!value.version_id||bankUUID.test(value.version_id))&&(!value.can_publish||(value.product_state==="DRAFT"&&value.seller_approved&&value.version_id&&value.offer_revision>0&&value.price_minor>0&&!value.blocking_reason)));
}

type Module = {id:string;version_id:string;title:string;ordinal:number};
type Lesson = {id:string;module_id:string;title:string;kind:"READING"|"VIDEO"|"ASSESSMENT";ordinal:number;body?:string;media_asset_ref?:string;completed?:boolean;passing_score?:number;available?:boolean};
type AuthorOutline = {state:string;version_id:string;modules:Module[];lessons:Lesson[]};
type Enrollment = {id:string;identity_id?:string;version_id:string;course_id?:string;course_title?:string;version_no?:number;state:string;access_state?:"ACTIVE"|"REVOKED"};

type Cohort = AcademyLearnerCohort;
type LearnerAppeal = {id:string;attempt_id:string;state:string;reason:string;submitted_at:string};
type LearnerAttempt = {id:string;lesson_id:string;attempt_no:number;result:"PENDING"|"PASSED"|"FAILED";score?:number;submitted_at:string;evaluated_at?:string};
type ReviewAttempt=AcademyReviewAttempt;


async function api<T>(path:string,body?:unknown,extraHeaders?:Record<string,string>,readSignal?:AbortSignal,redirect?:RequestRedirect):Promise<T>{
 const response=await fetch(path,{method:body===undefined?"GET":"POST",
  headers:{"Content-Type":"application/json",...extraHeaders},
  credentials:"same-origin",cache:"no-store",redirect,
  signal:readSignal??(body===undefined?AbortSignal.timeout(15000):undefined),
  body:body===undefined?undefined:JSON.stringify(body)});
 const data=await response.json().catch(()=>({}));
 if(!response.ok)throw Object.assign(new Error(data.message_safe||data.code||"Сервис временно недоступен"),{code:data.code,status:response.status});
 return data as T;
}

function draftWriteWasRejected(error:unknown):boolean{
 // Only definitive application-level rejections prove that no draft was
 // committed. A timeout or 5xx can happen after commit: reconcile those.
 const status=(error as {status?:number}|null)?.status;
 return status===400||status===401||status===403||status===404||status===409||status===422;
}


export default function AcademyPage(){
 const [view,setView]=useState<"home"|"courses"|"learning"|"catalog"|"reports"|"reviews">("home");
 const [editorStep,setEditorStep]=useState<"structure"|"media"|"publish"|"preview">("structure");
 const [showCreate,setShowCreate]=useState(false);
 const [catalog,setCatalog]=useState<Course[]>([]);
 const [catalogError,setCatalogError]=useState("");
 const [catalogNext,setCatalogNext]=useState(""),[catalogPrevious,setCatalogPrevious]=useState<string[]>([]),[catalogBusy,setCatalogBusy]=useState(false),[catalogSelected,setCatalogSelected]=useState("");
 const [catalogQuery,setCatalogQuery]=useState(""),[catalogSearch,setCatalogSearch]=useState("");
 const catalogEpoch=useRef(0),catalogSelection=useRef<AcademyCatalogSelection|null>(null),catalogStack=useRef<string[]>([]);
 const loadCatalog=useCallback(async(selection?:AcademyCatalogSelection,previous?:string[])=>{
  const epoch=++catalogEpoch.current;
  if(!selection&&!catalogSelection.current){
   const hash=window.location.hash;
   selection=hash.startsWith("#course-")&&bankUUID.test(hash.slice(8))?{selected:hash.slice(8)}:{};
  }
  const target=selection??catalogSelection.current??{};
  catalogSelection.current=target;
  if(previous)catalogStack.current=previous;
  setCatalogBusy(true);setCatalogError("");setCatalog([]);setCatalogNext("");setCatalogSelected(target.selected??"");setCatalogSearch(target.query??"");
  try{
   const page=await readAcademyCatalogPage<Course>(path=>api<unknown>(path),target);
   if(epoch!==catalogEpoch.current)return;
   setCatalog(page.courses);setCatalogNext(page.next_cursor??"");setCatalogPrevious([...catalogStack.current]);
  }catch(error){if(epoch===catalogEpoch.current){setCatalogError(error instanceof Error?error.message:"Ошибка загрузки каталога");setCatalogPrevious([]);}}
  finally{if(epoch===catalogEpoch.current)setCatalogBusy(false);}
 },[]);
 useEffect(()=>()=>{catalogEpoch.current++;},[]);
 const [mine,setMine]=useState<Course[]>([]);
 const [authorNext,setAuthorNext]=useState(""),[authorPrevious,setAuthorPrevious]=useState<string[]>([]);
 const authorOwner=useRef<string|undefined>(undefined),authorAfter=useRef("");
 const [ownedCoursesError,setOwnedCoursesError]=useState("");
 const [ownedCoursesLoaded,setOwnedCoursesLoaded]=useState(false);
 const [authorSessionMissing,setAuthorSessionMissing]=useState(false);
 const [enrollments,setEnrollments]=useState<Enrollment[]>([]);
 const [enrollmentNext,setEnrollmentNext]=useState("");
 const [enrollmentPrevious,setEnrollmentPrevious]=useState<string[]>([]);
 const [enrollmentProgress,setEnrollmentProgress]=useState<EnrollmentProgress|null>(null);
 const enrollmentOwner=useRef<string|undefined>(undefined),enrollmentAfter=useRef("");
 const [learningError,setLearningError]=useState("");
 const [verifiedCourseIDs,setVerifiedCourseIDs]=useState<string[]>([]);
 const [course,setCourse]=useState<Course|null>(null);
 const [openedDeepLink,setOpenedDeepLink]=useState(false);
 const [modules,setModules]=useState<Module[]>([]);
 const [lessons,setLessons]=useState<Lesson[]>([]);
 // Stable options prevent a parent redraw from resetting the author’s file
 // selection while the selected lesson is unchanged.
 const mediaLessonOptions=useMemo(()=>lessons.map(l=>({id:l.id,title:l.title,kind:l.kind,module_id:l.module_id})),[lessons]);
 const mediaModuleOptions=useMemo(()=>modules.map(m=>({id:m.id,title:m.title,ordinal:m.ordinal})),[modules]);
 const [focusedVideoLessonID,setFocusedVideoLessonID]=useState("");
 const [previewLessonID,setPreviewLessonID]=useState("");
 const [activeEnrollment,setActiveEnrollment]=useState<Enrollment|null>(null);
 const [certificate,setCertificate]=useState<AcademyLearnerCertificate|null>(null);
 const [certificates,setCertificates]=useState<AcademyLearnerCertificate[]>([]);
 const [certificatesUnavailable,setCertificatesUnavailable]=useState(true);
 const [certificateNext,setCertificateNext]=useState(""),[certificatePrevious,setCertificatePrevious]=useState<string[]>([]);
 const certificateOwner=useRef<string|undefined>(undefined),certificateAfter=useRef(""),certificateEpoch=useRef(0);
 const completionLock=useRef(false);
 const [cohorts,setCohorts]=useState<Cohort[]>([]);
 const [cohortError,setCohortError]=useState(false);
 const [cohortNext,setCohortNext]=useState(""),[cohortPrevious,setCohortPrevious]=useState<string[]>([]),[cohortPending,setCohortPending]=useState<string[]>([]);
 const cohortCursor=useRef("");
 const [appealError,setAppealError]=useState(false);
 const [authorCohorts,setAuthorCohorts]=useState<Cohort[]>([]);
 const [lessonPolicyOpen,setLessonPolicyOpen]=useState(false);
 const [cohortTitle,setCohortTitle]=useState("");
 const [cohortCapacity,setCohortCapacity]=useState(20);
 const [cohortStarts,setCohortStarts]=useState("");
 const [cohortCloses,setCohortCloses]=useState("");
 const [authorCohortPending,setAuthorCohortPending]=useState<AuthorCohortIntent|null>(null);
 const authorCohortLock=useRef(false);

 const [notice,setNotice]=useState("");
 const [busy,setBusy]=useState(false);
 const [freePending,setFreePending]=useState<FreeEnrollmentIntent|null>(null),freeLock=useRef(false);
 // A lost HTTP response must not lead to a second, non-idempotent draft POST.
 const [pendingDraft,setPendingDraft]=useState<{title:string;description:string;requestID:string}|null>(null);
 const [confirmedDraft,setConfirmedDraft]=useState<Course|null>(null);
 const [title,setTitle]=useState("");
 const [description,setDescription]=useState("");
 const [versionPending,setVersionPending]=useState<AcademyVersionIntent|null>(null),versionLock=useRef<symbol|null>(null);
 const [curriculumPending,setCurriculumPending]=useState<(CurriculumIntent&{confirmedItemID?:string})|null>(null);
 const curriculumLock=useRef<symbol|null>(null);
 const [moduleTitle,setModuleTitle]=useState("");
 const [structureAction,setStructureAction]=useState<"overview"|"module"|"lesson">("overview");
 const [lessonTitle,setLessonTitle]=useState("");
 const [lessonBody,setLessonBody]=useState("");
 const [lessonKind,setLessonKind]=useState<Lesson["kind"]>("VIDEO");
 const [moduleID,setModuleID]=useState("");
 const [passingScore,setPassingScore]=useState(80);
 const [assessmentExact,setAssessmentExact]=useState<Record<string,AssessmentSnapshot>>({});
 const [assessmentPending,setAssessmentPending]=useState<Record<string,AssessmentIntent>>({});
 const [assessmentConflicts,setAssessmentConflicts]=useState<Record<string,boolean>>({});
 const assessmentLock=useRef(false);
 const [attemptResponse,setAttemptResponse]=useState<Record<string,string>>({});
 const [learnerAttempts,setLearnerAttempts]=useState<LearnerAttempt[]>([]);
 const [attemptHistoryError,setAttemptHistoryError]=useState(false);
 const [learnerAppeals,setLearnerAppeals]=useState<LearnerAppeal[]>([]);
 const [attemptID,setAttemptID]=useState("");
 const [appealReviewGeneration,setAppealReviewGeneration]=useState(0);
 const [reviewPending,setReviewPending]=useState<AcademyReviewDecision|null>(null);
 const reviewLock=useRef(false),reviewOwner=useRef<string|undefined>(undefined),reviewLifecycleEpoch=useRef(0);
 const [reviewWatchGeneration,setReviewWatchGeneration]=useState(0);
 const reviewAfter=useRef("");const [reviewNext,setReviewNext]=useState(""),[reviewPrevious,setReviewPrevious]=useState<string[]>([]);
 const [pendingReviews,setPendingReviews]=useState<ReviewAttempt[]>([]);
 const [reviewError,setReviewError]=useState("");
 const [authorReport,setAuthorReport]=useState<AcademyAuthorReport|null>(null);
 const reportOwner=useRef<string|undefined>(undefined),reportAfter=useRef(""),reportEpoch=useRef(0);
 const [reportPrevious,setReportPrevious]=useState<string[]>([]),[reportBusy,setReportBusy]=useState(false);
 const [evaluationScore,setEvaluationScore]=useState(80);
 const [evaluationEvidence,setEvaluationEvidence]=useState("");
 const [rightsSource,setRightsSource]=useState("");
 const [rightsAgreed,setRightsAgreed]=useState(false);
 const [rightsRecorded,setRightsRecorded]=useState(false);
 const [publishError,setPublishError]=useState("");
 const [publicationPending,setPublicationPending]=useState<AcademyPublicationScope|null>(null);
 const publicationLock=useRef(false);
 const [rightsFeedback,setRightsFeedback]=useState("");
 const [offerFeedback,setOfferFeedback]=useState<{kind:"success"|"error";message:string}|null>(null);
 const [commercialPublication,setCommercialPublication]=useState<CommercialPublication|null>(null);
 const [commercialError,setCommercialError]=useState("");
 const [commercialBusy,setCommercialBusy]=useState(false);
 const commercialLock=useRef(false),commercialReadEpoch=useRef(0);
 const rightsInputRef=useRef<HTMLInputElement>(null);
 // The OAuth callback is consumed once per navigation; an unrelated refresh
 // must not reopen media and erase unsaved work in another editor step.
 const consumedCloudCallback=useRef<string|null>(null);
 const [offerMode,setOfferMode]=useState<"FREE"|"PAID">("FREE");
 const [offerPriceRub,setOfferPriceRub]=useState("1000");
 const [checkoutProblem,setCheckoutProblem]=useState<Record<string,string>>({});

 const checkoutLock=useRef(new Set<string>());
 const [checkoutBusy,setCheckoutBusy]=useState<Record<string,boolean>>({});
 const [purchaseStatuses,setPurchaseStatuses]=useState<Readonly<Record<string,BankStatus>>>({});
 const purchaseStatusRef=useRef<Readonly<Record<string,BankStatus>>>({});
 // One generation owns the currently visible protected course projection.
 // A newer selection or a canonical ownership revocation invalidates any
 // outstanding outline, lesson or rights read from the previous selection.
 const projection=useRef<{kind:"author"|"learner";id:string;version:string}|null>(null);
 const projectionEpoch=useRef(0);
 const authorOutline=useRef<AuthorOutline|null>(null);
 const navigationEpoch=useRef(0);
 const refreshEpoch=useRef(0);
 const identityEpoch=useRef(0);
 const invalidateProjection=useCallback(()=>{
  projectionEpoch.current++;projection.current=null;authorOutline.current=null;setLessonPolicyOpen(false);setCurriculumPending(null);setPublicationPending(null);
  if(curriculumLock.current){curriculumLock.current=null;setBusy(false);}
  setVersionPending(null);if(versionLock.current){versionLock.current=null;setBusy(false);}
  setCourse(null);setAuthorCohortPending(null);setCohortTitle("");setCohortStarts("");setCohortCloses("");setCommercialPublication(null);setCommercialError("");commercialReadEpoch.current++;setActiveEnrollment(null);setModules([]);setLessons([]);
  setCertificate(null);setEnrollmentProgress(null);setLearnerAttempts([]);setLearnerAppeals([]);setCohorts([]);setCohortNext("");setCohortPrevious([]);setCohortPending([]);cohortCursor.current="";setAssessmentExact({});setAssessmentPending({});setAssessmentConflicts({});setAttemptResponse({});
  setRightsRecorded(false);setRightsAgreed(false);setRightsSource("");
 },[]);
 const clearCertificateHistory=useCallback(()=>{
  certificateEpoch.current++;certificateOwner.current=undefined;certificateAfter.current="";
  setCertificates([]);setCertificateNext("");setCertificatePrevious([]);setCertificatesUnavailable(true);setCertificate(null);
 },[]);
 const invalidateIdentityViews=useCallback(()=>{
  identityEpoch.current++;invalidateProjection();setAppealReviewGeneration(value=>value+1);setFreePending(null);
  setMine([]);authorOwner.current=undefined;authorAfter.current="";setAuthorNext("");setAuthorPrevious([]);setEnrollments([]);enrollmentOwner.current=undefined;enrollmentAfter.current="";setEnrollmentNext("");setEnrollmentPrevious([]);reviewOwner.current=undefined;reviewAfter.current="";setReviewNext("");setReviewPrevious([]);setPendingReviews([]);setAttemptID("");setReviewPending(null);setEvaluationEvidence("");setAuthorReport(null);reportOwner.current=undefined;reportAfter.current="";reportEpoch.current++;setReportPrevious([]);setReportBusy(false);setAuthorCohorts([]);
  setVerifiedCourseIDs([]);clearCertificateHistory();
  setCheckoutProblem({});setCheckoutBusy({});setPurchaseStatuses({});purchaseStatusRef.current={};setOwnedCoursesLoaded(true);setAuthorSessionMissing(true);
  setOwnedCoursesError("Сессия автора завершилась.");setLearningError("Сессия завершилась.");setReviewError("Сессия завершилась.");
  setView(current=>current==="home"?"catalog":current);
 },[invalidateProjection,clearCertificateHistory]);
 const closeChangedLearning=useCallback((error:unknown,replacement?:Enrollment)=>{
  navigationEpoch.current++;refreshEpoch.current++;
  if(academyAuthorityRejected(error,true)){invalidateIdentityViews();setNotice(error instanceof Error?error.message:"Доступ к обучению не подтверждён.");return;}
  const confirmed=replacement??academyChangedEnrollment<Enrollment>(error,enrollmentOwner.current);
  invalidateProjection();
  if(confirmed){
   if(error instanceof AcademyEnrollmentChanged&&error.owner)enrollmentOwner.current=error.owner;
   setEnrollments(existing=>academyMergeExactEnrollment(existing,[confirmed]));setLearningError("");
  }else{
   setEnrollments([]);enrollmentOwner.current=undefined;enrollmentAfter.current="";setEnrollmentNext("");setEnrollmentPrevious([]);
   setLearningError("Доступ к открытому курсу больше не подтверждён.");
  }
  clearCertificateHistory();setVerifiedCourseIDs([]);
  setNotice("Доступ к открытому курсу больше не подтверждён. Откройте актуальное обучение повторно.");
 },[invalidateIdentityViews,invalidateProjection,clearCertificateHistory]);
 const refresh=useCallback(async()=>{
  const epoch=++refreshEpoch.current,identity=identityEpoch.current,reviewEpoch=reviewLifecycleEpoch.current,expectedReviewOwner=reviewOwner.current,reviewCursor=reviewAfter.current;
  type Result<T>=PromiseSettledResult<T>;
  // Apply each independent canonical read as it settles. A public catalog
  // outage or a slow report must not hold private author/learner history.
  const read=async<T,>(promise:Promise<T>,apply:(result:Result<T>)=>void,publicRead=false):Promise<Result<T>>=>{
   const result:Result<T>=await promise.then(value=>({status:"fulfilled" as const,value}),
    reason=>({status:"rejected" as const,reason}));
   if(epoch===refreshEpoch.current&&(publicRead||identity===identityEpoch.current)){
    if(!publicRead&&result.status==="rejected"&&academyAuthorityRejected(result.reason))invalidateIdentityViews();
    else apply(result);
   }
   return result;
  };
  const publicCourses=loadCatalog();
  const expectedAuthor=authorOwner.current;
  const expectedReportOwner=reportOwner.current??expectedAuthor,reportCursor=reportAfter.current,reportReadEpoch=++reportEpoch.current;
  const owned=read(api<unknown>(academyAuthorCoursePagePath(authorAfter.current),undefined,expectedAuthor?{"X-Academy-Identity":expectedAuthor}:undefined).then(value=>requireAcademyAuthorCoursePage<Course>(value,expectedAuthor)),result=>{
   if(result.status==="fulfilled"){
    if(result.value.identity_id&&[enrollmentOwner.current,reportOwner.current].some(old=>old&&old!==result.value.identity_id)){invalidateIdentityViews();return;}
    authorOwner.current=result.value.identity_id;setAuthorNext(result.value.next_cursor??"");
    setMine(result.value.courses);setOwnedCoursesError("");setAuthorSessionMissing(false);
   }else{
    setMine([]);setAuthorNext("");setOwnedCoursesError(result.reason instanceof Error?result.reason.message:"Не удалось проверить авторскую сессию");
    setAuthorSessionMissing((result.reason as {code?:string})?.code==="CLIENT_SESSION_REQUIRED");
   }
   const selected=projection.current;
   if(selected?.kind==="author"){
    if(result.status==="rejected")invalidateProjection();
    else{
     const visible=result.value.courses.find(c=>c.id===selected.id);
     if(visible&&visible.version_id!==selected.version)invalidateProjection();
     else if(!visible){
      const owner=result.value.identity_id;
      if(!owner)invalidateProjection();
      else void api<unknown>(academyAuthorCoursePagePath("",selected.id),undefined,{"X-Academy-Identity":owner})
       .then(value=>requireAcademyAuthorCoursePage<Course>(value,owner,selected.id))
       .then(exact=>{if(epoch===refreshEpoch.current&&identity===identityEpoch.current&&projection.current===selected&&exact.courses[0].version_id!==selected.version)invalidateProjection();})
       .catch(error=>{if(epoch===refreshEpoch.current&&identity===identityEpoch.current&&projection.current===selected){if(academyAuthorityRejected(error,true))invalidateIdentityViews();else invalidateProjection();}});
     }
    }
   }
   setOwnedCoursesLoaded(true);
  });
  const certificateReadEpoch=++certificateEpoch.current,certificateCursor=certificateAfter.current;
  const certificateExpectedOwner=certificateOwner.current??enrollmentOwner.current;
  const learning=read(api<unknown>(academyEnrollmentPagePath(enrollmentAfter.current),undefined,enrollmentOwner.current?{"X-Academy-Identity":enrollmentOwner.current}:undefined).then(value=>requireAcademyEnrollmentPage<Enrollment>(value,enrollmentOwner.current)),result=>{
   if(result.status==="fulfilled"){if((authorOwner.current&&authorOwner.current!==result.value.identity_id)||(certificateOwner.current&&certificateOwner.current!==result.value.identity_id)){invalidateIdentityViews();return;}enrollmentOwner.current=result.value.identity_id;setEnrollmentNext(result.value.next_cursor??"");setEnrollments(result.value.enrollments);}else{setEnrollmentNext("");setEnrollments([]);}
   const selected=projection.current;
   if(selected?.kind==="learner"&&(result.status==="rejected"||(result.value.enrollments.some(e=>e.id===selected.id)&&!academyEnrollmentStillActive({id:selected.id,version_id:selected.version},result.value.enrollments))))invalidateProjection();
   setLearningError(result.status==="rejected"?result.reason instanceof Error?result.reason.message:"Не удалось проверить зачисления":"");
  });
  const defaultView=Promise.all([owned,learning]).then(([o,l])=>{
   if(epoch!==refreshEpoch.current||identity!==identityEpoch.current)return;
   if(o.status==="rejected"&&l.status==="rejected")setView(current=>current==="home"?"catalog":current);
   if(o.status==="fulfilled"&&o.value.courses.length===0&&l.status==="fulfilled"&&l.value.enrollments.length>0)setView(current=>current==="home"?"learning":current);
  });
  await Promise.all([publicCourses,defaultView,
   read(api<unknown>(academyReviewQueuePagePath(reviewCursor),undefined,expectedReviewOwner?{"X-Academy-Identity":expectedReviewOwner}:undefined).then(value=>requireAcademyReviewQueue(value,expectedReviewOwner,reviewCursor)),r=>{
    if(reviewEpoch!==reviewLifecycleEpoch.current||document.visibilityState!=="visible")return;
    if(r.status==="fulfilled"){
     const owner=r.value.identity_id;if(owner&&[authorOwner.current,enrollmentOwner.current,reviewOwner.current].some(old=>old&&old!==owner)){invalidateIdentityViews();return;}
     reviewOwner.current=owner;setReviewNext(r.value.next_cursor??"");setPendingReviews(r.value.attempts);setReviewError("");
    }else{if((r.reason as {status?:number})?.status===403){invalidateIdentityViews();return;}setReviewNext("");setPendingReviews([]);setAttemptID("");setEvaluationEvidence("");setReviewError(r.reason instanceof Error?r.reason.message:"Не удалось проверить работы");}
   }),
   read(api<unknown>(academyAuthorReportPath(reportCursor),undefined,expectedReportOwner?{"X-Academy-Identity":expectedReportOwner}:undefined).then(value=>requireAcademyAuthorReport(value,expectedReportOwner,reportCursor)),r=>{
    if(reportEpoch.current!==reportReadEpoch)return;
    setReportBusy(false);
    if(r.status==="fulfilled"){
      if(r.value.identity_id&&authorOwner.current&&r.value.identity_id!==authorOwner.current){invalidateIdentityViews();return;}
      reportOwner.current=r.value.identity_id;setAuthorReport(r.value);
    }else setAuthorReport(null);
   }),
   read(owned.then(()=>api<{identity_id?:string;cohorts:Cohort[]}>("/v1/academy/author/cohorts",undefined,authorOwner.current?{"X-Academy-Identity":authorOwner.current}:undefined)),r=>{
    if(r.status==="fulfilled"&&r.value.identity_id&&r.value.identity_id===authorOwner.current)setAuthorCohorts(r.value.cohorts);else setAuthorCohorts([]);
   }),
   read(api<{course_ids:string[]}>("/v1/academy/me/course-access"),r=>setVerifiedCourseIDs(r.status==="fulfilled"?r.value.course_ids:[])),
   read(api<unknown>(academyCertificatePagePath(certificateCursor),undefined,certificateExpectedOwner?{"X-Academy-Identity":certificateExpectedOwner}:undefined).then(value=>requireAcademyCertificatePage(value,certificateExpectedOwner,certificateCursor)),r=>{
    if(certificateReadEpoch!==certificateEpoch.current)return;
    if(r.status==="rejected"){if(academyAuthorityRejected(r.reason,true))invalidateIdentityViews();else {certificateEpoch.current++;certificateOwner.current=undefined;certificateAfter.current="";setCertificates([]);setCertificateNext("");setCertificatePrevious([]);setCertificatesUnavailable(true);}return;}
    if(enrollmentOwner.current&&enrollmentOwner.current!==r.value.identity_id){invalidateIdentityViews();return;}
    certificateOwner.current=r.value.identity_id;setCertificates(r.value.certificates);setCertificateNext(r.value.next_cursor??"");setCertificatesUnavailable(false);
   })
  ]);
 },[invalidateProjection,invalidateIdentityViews,clearCertificateHistory,loadCatalog]);
 const navigateReportPage=async(after:string,previous:string[])=>{
  const owner=reportOwner.current;if(!owner||reportBusy)return;
  const epoch=++reportEpoch.current,identity=identityEpoch.current;setReportBusy(true);setAuthorReport(null);
  try{const value=requireAcademyAuthorReport(await api<unknown>(academyAuthorReportPath(after),undefined,{"X-Academy-Identity":owner}),owner,after);
   if(epoch!==reportEpoch.current||identity!==identityEpoch.current)return;
   reportAfter.current=after;setReportPrevious(previous);setAuthorReport(value);
  }catch(error){if(epoch===reportEpoch.current&&identity===identityEpoch.current){if(academyAuthorityRejected(error,true))invalidateIdentityViews();else{reportAfter.current="";setReportPrevious([]);void refresh();}}}
  finally{if(epoch===reportEpoch.current)setReportBusy(false);}
 };
 useEffect(()=>{
  const invalidate=()=>{reviewLifecycleEpoch.current++;setReviewWatchGeneration(n=>n+1);if(document.visibilityState!=="visible"){clearCertificateHistory();reviewOwner.current=undefined;reviewAfter.current="";setReviewNext("");setReviewPrevious([]);setPendingReviews([]);setAttemptID("");setEvaluationEvidence("");setReviewPending(null);}else void refresh();};
  document.addEventListener("visibilitychange",invalidate);
  return ()=>{document.removeEventListener("visibilitychange",invalidate);certificateEpoch.current++;};
 },[clearCertificateHistory,refresh]);
 useEffect(()=>{
  if(view!=="reviews"||busy||reviewPending!==null||document.visibilityState!=="visible")return;
  const epoch=navigationEpoch.current,identity=identityEpoch.current,reviewEpoch=reviewLifecycleEpoch.current;
  const current=()=>epoch===navigationEpoch.current&&identity===identityEpoch.current&&reviewEpoch===reviewLifecycleEpoch.current&&document.visibilityState==="visible";
  return watchAcademyReviewQueue(async signal=>{
   const expected=reviewOwner.current,cursor=reviewAfter.current;const queue=requireAcademyReviewQueue(await api<unknown>(academyReviewQueuePagePath(cursor),undefined,expected?{"X-Academy-Identity":expected}:undefined,signal),expected,cursor);
   if(!current()||signal.aborted)throw Error("ACADEMY_REVIEW_CONTEXT_CHANGED");
   if(queue.identity_id&&[authorOwner.current,enrollmentOwner.current].some(old=>old&&old!==queue.identity_id))throw Object.assign(Error("Сессия автора изменена."),{status:403});
   reviewOwner.current=queue.identity_id;setReviewNext(queue.next_cursor??"");return queue;
  },current,
   items=>{
    setPendingReviews(items);setReviewError("");
    if(attemptID&&!items.some(item=>item.attempt_id===attemptID)){setAttemptID("");setEvaluationEvidence("");}
   },error=>{
    if(academyAuthorityRejected(error)||(error as {status?:number})?.status===403){invalidateIdentityViews();return;}
    setReviewNext("");setPendingReviews([]);setAttemptID("");setEvaluationEvidence("");
    setReviewError("Очередь проверки работ больше не подтверждена.");
   });
 },[view,busy,reviewPending,attemptID,reviewWatchGeneration,invalidateIdentityViews]);
 function navigateReviewPage(after:string,previous:string[]){
  if(busy||reviewPending!==null||!reviewOwner.current)return;
  reviewLifecycleEpoch.current++;reviewAfter.current=after;setReviewPrevious(previous);setReviewNext("");setPendingReviews([]);setAttemptID("");setEvaluationEvidence("");setReviewWatchGeneration(n=>n+1);void refresh();
 }
 useEffect(()=>{void refresh().catch(error=>setNotice(String(error)))},[refresh]);
 useEffect(()=>{const changed=()=>{invalidateIdentityViews();void refresh();};window.addEventListener("apgic:client-session-established",changed);return()=>window.removeEventListener("apgic:client-session-established",changed);},[invalidateIdentityViews,refresh]);
 useEffect(()=>{
  if(view!=="learning"||!activeEnrollment)return;
  const epoch=projectionEpoch.current;
  return watchAcademyEnrollment(activeEnrollment,
   signal=>api<unknown>(academyEnrollmentPagePath("",activeEnrollment.id),undefined,enrollmentOwner.current?{"X-Academy-Identity":enrollmentOwner.current}:undefined,signal).then(value=>requireAcademyEnrollmentPage<Enrollment>(value,enrollmentOwner.current,activeEnrollment.id)),
   ()=>epoch===projectionEpoch.current&&projection.current?.kind==="learner",
   (current,data)=>{const page=requireAcademyEnrollmentPage<Enrollment>(data,enrollmentOwner.current,activeEnrollment.id);setEnrollmentProgress(page.progress??null);setEnrollments(existing=>academyMergeExactEnrollment(existing,current));},
   (error,current)=>{
    closeChangedLearning(error,current?academyConfirmedEnrollmentReplacement(current,activeEnrollment):undefined);
   });
 },[activeEnrollment,view,closeChangedLearning]);
 useEffect(()=>{
  const outline=authorOutline.current;
  if(view!=="courses"||editorStep!=="preview"||!course||!outline)return;
  const epoch=projectionEpoch.current;
  return watchAcademyAuthorOutline(outline,
   signal=>api<AuthorOutline>(`/v1/academy/courses/${encodeURIComponent(course.id)}/versions/${encodeURIComponent(course.version_id)}/outline`,undefined,undefined,signal),
   ()=>epoch===projectionEpoch.current&&projection.current?.kind==="author",
   error=>{
    navigationEpoch.current++;refreshEpoch.current++;
    if(academyAuthorityRejected(error))invalidateIdentityViews();
    else{
     invalidateProjection();setMine([]);setOwnedCoursesLoaded(false);
     setOwnedCoursesError("Предпросмотр закрыт: доступ или версия курса изменились.");
     void refresh();
    }
    setEditorStep("structure");setNotice("Предпросмотр закрыт. Откройте курс повторно.");
   });
 },[course,editorStep,view,invalidateIdentityViews,invalidateProjection,refresh]);
 function linkedOrder(courseID:string):string|null{
  if(typeof window==="undefined")return null;
  const selected=new URLSearchParams(window.location.search).get("course-order");
  return selected&&bankUUID.test(selected)&&window.location.hash==="#course-"+courseID?selected:null;
 }
 async function buyCourse(c:Course,readOnly=false){
  const expectedOrder=linkedOrder(c.id);
  if(checkoutLock.current.has(c.id))return;
  const identity=identityEpoch.current;
  let checkoutOwner:string|undefined;
  checkoutLock.current.add(c.id);setCheckoutBusy(prev=>({...prev,[c.id]:true}));
  setCheckoutProblem(prev=>({...prev,[c.id]:""}));
  const show=async(status:BankStatus)=>{
   requireBankStatus(status,c.id,expectedOrder??undefined);
   if(identity!==identityEpoch.current||!checkoutOwner)return;
   const check=await readBankHistory("",undefined,checkoutOwner);
   if(check.identity_id!==checkoutOwner||identity!==identityEpoch.current){invalidateIdentityViews();return;}
   await refresh();
   if(identity!==identityEpoch.current)return;
   const fresh=await readBankOrderDetail(status.order_id,checkoutOwner,undefined,c.id);
   if(identity===identityEpoch.current)setCheckoutProblem(prev=>({...prev,[c.id]:bankOrderLabel(fresh)}));
  };
  try{
   // Resolve the current signed account and durable order, not sessionStorage.
   const owner=await readBankHistory();checkoutOwner=owner.identity_id;
   let existing:BankStatus|null=null;
   try{existing=expectedOrder?await readBankOrderDetail(expectedOrder,owner.identity_id,undefined,c.id):requireBankStatus(await api<unknown>(`/v1/academy/courses/${c.id}/checkout/status`,undefined,{"X-Checkout-Identity":owner.identity_id}),c.id);}
   catch(error){if(expectedOrder||(error as {status?:number})?.status!==404)throw error;}
   if(identity!==identityEpoch.current)return;
   if(existing&&(readOnly||existing.next_action!=="CONTINUE_CHECKOUT")){await show(existing);return;}
   if(readOnly){setCheckoutProblem(prev=>({...prev,[c.id]:"Заказ пока не найден на сервере."}));return;}
   // A new device key still resolves the same one-time order under DB lock;
   // only unclaimed CREATED may proceed. SENT is never resubmitted.
   const headers={"Idempotency-Key":crypto.randomUUID(),"X-Checkout-Identity":owner.identity_id};
   const result=await api<BankRedirect>(`/v1/academy/courses/${c.id}/checkout`,{},headers);
   if(!bankUUID.test(result.order_id)||result.state!=="SENT"||(existing&&existing.order_id!==result.order_id))throw new Error("Банк не подтвердил создание платёжной формы.");
   const target=bankPaymentURL(result.payment_url);
   const confirmed=await readBankOrderDetail(result.order_id,owner.identity_id,undefined,c.id);
   const current=await readBankHistory();
   if(identity!==identityEpoch.current||owner.identity_id!==current.identity_id||confirmed.order_id!==result.order_id||confirmed.course_id!==c.id||confirmed.payment_state!=="SENT")return;
   window.location.assign(target);
  }catch(error){
   if(identity!==identityEpoch.current)return;
   if(academyAuthorityRejected(error)){invalidateIdentityViews();return;}
   // A transport failure may have happened after commit. Read only, never
   // automatically repeat the operation with a fresh key.
   try{if(!checkoutOwner)throw error;await show(expectedOrder?await readBankOrderDetail(expectedOrder,checkoutOwner,undefined,c.id):await api<BankStatus>(`/v1/academy/courses/${c.id}/checkout/status`,undefined,{"X-Checkout-Identity":checkoutOwner}));}
   catch(readError){if(identity===identityEpoch.current){if(academyAuthorityRejected(readError))invalidateIdentityViews();else setCheckoutProblem(prev=>({...prev,[c.id]:error instanceof Error?error.message:"Оплата пока недоступна."}));}}
  }finally{checkoutLock.current.delete(c.id);if(identity===identityEpoch.current)setCheckoutBusy(prev=>({...prev,[c.id]:false}));}
 }

 const onPurchaseHistory=useCallback((orders:readonly BankStatus[])=>{
  const next=Object.fromEntries(orders.map(order=>[order.course_id,order]));
  if(orders.some(order=>order.next_action==="OPEN_COURSE"&&purchaseStatusRef.current[order.course_id]?.next_action!=="OPEN_COURSE")||
  Object.values(purchaseStatusRef.current).some(order=>order.next_action==="OPEN_COURSE"&&next[order.course_id]?.next_action!=="OPEN_COURSE"))void refresh();
  purchaseStatusRef.current=next;setPurchaseStatuses(next);
 },[refresh]);

 // Links from the specialist workspace select a real Academy section.
 // OAuth course/version return parameters remain owned by the existing effect.
 useEffect(()=>{
  const params=new URLSearchParams(window.location.search);
  const tab=params.get("tab");
  if(tab==="reviews"||tab==="reports"||tab==="learning"||tab==="catalog")setView(tab);
  if(tab==="courses"){setView("courses");if(params.get("create")==="1")setShowCreate(true);}
 },[]);

 // Same-page links and browser history may change only the hash without
 // remounting Academy. Resolve the new exact public course instead of merely
 // scrolling the old page, and invalidate any previous protected view.
 useEffect(()=>{
  const changed=()=>{
   const hash=window.location.hash;
   const selected=hash.startsWith("#course-")&&bankUUID.test(hash.slice(8))?hash.slice(8):"";
   if(selected&&catalogSelection.current?.selected!==selected){
    navigationEpoch.current++;invalidateProjection();setView("catalog");setCatalogQuery("");void loadCatalog({selected},[]);
   }else if(!selected&&catalogSelection.current?.selected){void loadCatalog({},[]);}
  };
  window.addEventListener("hashchange",changed);
  return()=>window.removeEventListener("hashchange",changed);
 },[invalidateProjection,loadCatalog]);
 useEffect(()=>{
  if(view!=="catalog"||catalog.length===0)return;
  const hash=window.location.hash;
  if(!hash.startsWith("#course-")||!bankUUID.test(hash.slice(8)))return;
  document.getElementById(hash.slice(1))?.scrollIntoView({block:"start"});
 },[view,catalog]);

 const readCommercialPublication=useCallback(async(selected:Course)=>{
  const epoch=++commercialReadEpoch.current,identity=identityEpoch.current;
  setCommercialPublication(null);setCommercialError("");
  try{
   const value=await api<CommercialPublication>(`/v1/academy/courses/${selected.id}/commercial-publication`);
   if(epoch!==commercialReadEpoch.current||identity!==identityEpoch.current||projection.current?.id!==selected.id)return;
   if(!validCommercialPublication(value,selected))throw new Error("Коммерческое состояние не подтверждено сервером.");
   setCommercialPublication(value);
  }catch(error){if(epoch===commercialReadEpoch.current&&identity===identityEpoch.current&&projection.current?.id===selected.id){
   if(academyAuthorityRejected(error)){invalidateIdentityViews();return;}
   setCommercialError(error instanceof Error?error.message:"Не удалось проверить коммерческую публикацию.");
  }}
 },[invalidateIdentityViews]);
 useEffect(()=>{
  if(view==="courses"&&course&&course.access_mode==="PAID")void readCommercialPublication(course);
  else{commercialReadEpoch.current++;setCommercialPublication(null);setCommercialError("");}
 },[view,course,readCommercialPublication]);
 async function publishCommercialOffer(){
  const selected=course,state=commercialPublication;
  if(!selected||!state||!state.can_publish||!state.version_id||commercialLock.current||offerMode!=="PAID"||Number(offerPriceRub)*100!==state.price_minor||selected.price_minor!==state.price_minor)return;
  const epoch=projectionEpoch.current,identity=identityEpoch.current;
  const current=()=>epoch===projectionEpoch.current&&identity===identityEpoch.current&&projection.current?.id===selected.id;
  commercialLock.current=true;setCommercialBusy(true);setCommercialError("");
  try{
   const published=await api<CommercialPublication>(`/v1/academy/courses/${selected.id}/commercial-publication`,{
    expected_version_id:state.version_id,expected_offer_revision:state.offer_revision,
   });
   if(!current())return;
   if(!validCommercialPublication(published,selected)||published.product_state!=="PUBLISHED"||published.version_id!==state.version_id||published.offer_revision!==state.offer_revision||published.price_minor!==state.price_minor)throw new Error("Коммерческая публикация не подтверждена.");
   const confirmed=await api<CommercialPublication>(`/v1/academy/courses/${selected.id}/commercial-publication`);
   if(!current())return;
   if(!validCommercialPublication(confirmed,selected)||confirmed.product_state!=="PUBLISHED"||confirmed.version_id!==state.version_id||confirmed.offer_revision!==state.offer_revision||confirmed.price_minor!==state.price_minor)throw new Error("Коммерческая публикация не подтверждена повторным чтением.");
   setCommercialPublication(confirmed);
   // Public catalog is never inferred from author-only write response.
   if(current())await loadCatalog({},[]);
  }catch(error){if(current()){
   if(academyAuthorityRejected(error)){invalidateIdentityViews();return;}
   // Unknown response can be a committed publication. Reconcile read-only;
   // never automatically repeat the explicit mutation.
   await readCommercialPublication(selected);
   if(current())setCommercialError(error instanceof Error?error.message:"Не удалось подтвердить публикацию.");
  }}finally{commercialLock.current=false;setCommercialBusy(false);}
 }

 async function startFreeEnrollment(selected?:Course){
  if(freeLock.current||(!selected&&!freePending))return;
  const identity=identityEpoch.current,navigation=navigationEpoch.current;
  const current=()=>identity===identityEpoch.current&&navigation===navigationEpoch.current&&document.visibilityState==="visible";
  freeLock.current=true;setBusy(true);setNotice("");
  let intent=freePending;
  try{
   if(!intent){
    if(!selected||selected.access_mode!=="FREE")return;
    const owner=enrollmentOwner.current??authorOwner.current;
    const page=requireAcademyEnrollmentPage<Enrollment>(await api<unknown>(academyEnrollmentPagePath(),undefined,owner?{"X-Academy-Identity":owner}:undefined,AbortSignal.timeout(10000),"error"),owner);
    if(!current())return;
    if(!page.identity_id)throw Error("Текущая сессия не подтверждена.");
    enrollmentOwner.current=page.identity_id;
    intent=freeEnrollmentIntent(page.identity_id,selected.id,selected.version_id);
    setFreePending(intent);
   }
   const result=await confirmFreeEnrollment(intent,(path,body,headers)=>api<unknown>(path,body,headers,AbortSignal.timeout(15000),"error"),current,freePending!==null);
   if(!result||!current())return;
   setFreePending(null);
   try{if(!await loadLearning(result))return;setNotice("Право на обучение подтверждено.");}
   catch{setView("learning");setActiveEnrollment(null);setNotice("Зачисление подтверждено сервером, но уроки временно не открылись. Найдите курс в «Моём обучении» и нажмите «Продолжить» позже.");}
   await refresh();
  }catch(error){
   if(!current())return;
   const code=(error as {status?:number})?.status;
   if(code===401||code===403){invalidateIdentityViews();return;}
   if(!(error instanceof FreeEnrollmentUnconfirmed))setFreePending(null);
   if(code===409||code===402){await refresh();if(current())setNotice("Условия или версия курса изменились. Выберите актуальную версию повторно.");}
   else setNotice(error instanceof Error?error.message:"Зачисление не выполнено.");
  }finally{freeLock.current=false;setBusy(false);}
 }
 async function act<T>(work:()=>Promise<T>,after:(result:T)=>Promise<unknown>|unknown){
  const navigation=navigationEpoch.current;
  setBusy(true);setNotice("");
  try{const result=await work();if(navigation===navigationEpoch.current)await after(result);await refresh()}
  catch(error){if(navigation===navigationEpoch.current)setNotice(error instanceof Error?error.message:"Операция не выполнена")}
  finally{setBusy(false)}
 }
 async function submitAuthorCohort(readOnly=false,retry=false){
  if(authorCohortLock.current||!course||course.state!=="PUBLISHED"||!authorOwner.current)return;
  const owner=authorOwner.current,version=course.version_id,epoch=projectionEpoch.current,identity=identityEpoch.current;
  const current=()=>epoch===projectionEpoch.current&&identity===identityEpoch.current&&authorOwner.current===owner&&projection.current?.kind==="author"&&projection.current.version===version&&document.visibilityState==="visible";
  let intent=authorCohortPending;
  try{
   if(!intent){if(readOnly||retry)return;intent=authorCohortIntent(owner,version,crypto.randomUUID(),{label:cohortTitle,capacity:cohortCapacity,starts_at:new Date(cohortStarts).toISOString(),enrollment_closes_at:cohortCloses?new Date(cohortCloses).toISOString():null});}
   if(intent.owner!==owner||intent.version!==version||!current())return;
  }catch(error){setNotice(error instanceof Error?error.message:"Проверьте даты потока.");return;}
  if(authorCohortPending&&!readOnly&&!retry)return;
  authorCohortLock.current=true;setBusy(true);setAuthorCohortPending(intent);setNotice("");
  try{
   const item=await confirmAuthorCohort(intent,(path,body,headers)=>api<unknown>(path,body,headers,AbortSignal.timeout(15000),"error"),current,readOnly);
   if(!item||!current())return;
   setAuthorCohortPending(null);setCohortTitle("");setCohortStarts("");setCohortCloses("");
   setAuthorCohorts(previous=>[...previous.filter(x=>x.id!==item.id),item]);setNotice("Учебный поток создан и подтверждён сервером.");
  }catch(error){
   if(!current())return;
   const code=(error as {status?:number})?.status;
   if(code===401||code===403){invalidateIdentityViews();return;}
   // Even a readback 404 is not proof that an ambiguous write never committed.
   if(!readOnly&&(code===400||code===409||code===422)){setAuthorCohortPending(null);setNotice(error instanceof Error?error.message:"Создание отклонено.");return;}
   setNotice("Создание потока пока не подтверждено. Проверьте то же создание либо повторите только тот же запрос.");
  }finally{authorCohortLock.current=false;setBusy(false);}
 }
 async function submitReview(){
  if(reviewLock.current)return;
  const item=pendingReviews.find(work=>work.attempt_id===attemptID);
  let decision:AcademyReviewDecision;
  try{
   if(reviewPending)decision=reviewPending;
   else if(item&&!reviewError)decision=academyReviewDecision(item,evaluationScore,evaluationEvidence);
   else throw new Error("Выберите работу из актуальной очереди.");
  }catch(error){setNotice(error instanceof Error?error.message:"Не удалось проверить решение.");return;}
  const nav=navigationEpoch.current,identity=identityEpoch.current,owner=reviewOwner.current,reviewEpoch=reviewLifecycleEpoch.current,readOnly=reviewPending!==null;
  if(!owner){setNotice("Подтвердите текущую очередь автора заново.");return;}
  const current=()=>nav===navigationEpoch.current&&identity===identityEpoch.current&&owner===reviewOwner.current&&reviewEpoch===reviewLifecycleEpoch.current&&document.visibilityState==="visible";
  reviewLock.current=true;setBusy(true);setReviewPending(decision);setPendingReviews([]);
  try{
   await confirmAcademyGrade((path,body,expected,signal)=>api<unknown>(path,body,expected?{"X-Academy-Identity":expected}:undefined,signal,"error"),decision,owner,current,readOnly);
   if(!current())return;
   setReviewPending(null);setAttemptID("");setEvaluationEvidence("");
   setPendingReviews(previous=>previous.filter(work=>work.attempt_id!==decision.attempt.attempt_id));
   setNotice("Оценка подтверждена сервером.");
   await refresh();
  }catch(error){
   if(!current())return;
   if(academyAuthorityRejected(error)||(error as {status?:number})?.status===403){invalidateIdentityViews();return;}
   if([400,402,404,409,422].includes((error as {status:number})?.status)){
    setReviewPending(null);setAttemptID("");setEvaluationEvidence("");setPendingReviews([]);
    setNotice(error instanceof Error?error.message:"Изменение не разрешено.");
    await refresh();return;
   }
   setPendingReviews([]);setAttemptID("");
   setNotice("Ответ не подтверждён. Проверьте то же решение только чтением, без повторной записи.");
  }finally{reviewLock.current=false;setBusy(false);}
 }
 const loadOutline=useCallback(async (selected:Course)=>{
  const epoch=++projectionEpoch.current;projection.current={kind:"author",id:selected.id,version:selected.version_id};authorOutline.current=null;setCurriculumPending(null);setAuthorCohortPending(null);setCohortTitle("");setCohortStarts("");setCohortCloses("");
  setPublicationPending(null);setPublishError("");setRightsFeedback("");setOfferFeedback(null);setCommercialPublication(null);setCommercialError("");commercialReadEpoch.current++;setRightsRecorded(false);setRightsAgreed(false);setRightsSource("");
  setOfferMode(selected.access_mode==="PAID"?"PAID":"FREE");
  setOfferPriceRub(selected.price_minor?String(selected.price_minor/100):"1000");
  setView("courses");setCourse(selected);setModules([]);setLessons([]);setPreviewLessonID("");setFocusedVideoLessonID("");setActiveEnrollment(null);setCertificate(null);setLearnerAttempts([]);setCohorts([]);setCohortNext("");setCohortPrevious([]);setCohortPending([]);cohortCursor.current="";
  const d=await api<AuthorOutline>(
   `/v1/academy/courses/${selected.id}/versions/${selected.version_id}/outline`).catch(error=>{
    if(epoch!==projectionEpoch.current)return null;
    if(academyAuthorityRejected(error))invalidateIdentityViews();else invalidateProjection();
    throw error;
   });
  if(!d||epoch!==projectionEpoch.current)return false;
  if(!academyAuthorOutlineIsValid(selected.version_id,d)){invalidateProjection();throw new Error("Не удалось подтвердить версию курса.");}
  const outlineState=selected.state==="ARCHIVED"?"ARCHIVED":d.state;
  authorOutline.current=d;setCourse({...selected,state:outlineState});setModules(d.modules);setLessons(d.lessons);setModuleID(d.modules[0]?.id||"");
  if(outlineState==="DRAFT"){
   try{
    const rights=await api<{confirmed:boolean;provenance_ref:string}>(
     `/v1/academy/courses/${selected.id}/versions/${selected.version_id}/rights/original`);
    if(epoch!==projectionEpoch.current)return false;
    if(rights.confirmed){
     setRightsRecorded(true);setRightsSource(rights.provenance_ref);setRightsAgreed(true);
     setRightsFeedback("Права уже подтверждены для этой версии.");
    }
   }catch(error){
    if(epoch!==projectionEpoch.current)return false;
    if(academyAuthorityRejected(error)){invalidateIdentityViews();return false;}
    if(academyAuthorityRejected(error,true)){invalidateProjection();return false;}
    setRightsFeedback("Не удалось проверить сохранённые права. Можно подтвердить их заново.");
   }
  }
  setStructureAction("overview");return true;
 },[invalidateProjection,invalidateIdentityViews]);
 const readAuthorCourse=useCallback(async(id:string)=>{
  const epoch=identityEpoch.current,owner=authorOwner.current;
  const value=await api<unknown>(owner?academyAuthorCoursePagePath("",id):academyAuthorCoursePagePath(),undefined,owner?{"X-Academy-Identity":owner}:undefined);
  const page=requireAcademyAuthorCoursePage<Course>(value,owner,owner?id:undefined);
  if(epoch!==identityEpoch.current)throw Error("Сессия автора изменилась.");
  const found=page.courses.find(item=>item.id===id);
  if(!found)throw Error("Курс не относится к текущему автору.");
  return found;
 },[]);
 async function newAuthorVersion(c:Course,readOnly=false){
  const owner=authorOwner.current;
  if(versionLock.current||!owner||document.visibilityState!=="visible"||Boolean(versionPending)!==readOnly)return;
  let intent:AcademyVersionIntent;
  try{intent=versionPending??academyVersionIntent(owner,c);if(intent.owner!==owner||intent.course!==c.id)throw Error("Сессия автора изменилась.");}
  catch(error){setNotice(error instanceof Error?error.message:"Подтвердите текущий курс.");return;}
  const nav=navigationEpoch.current,identity=identityEpoch.current,lock=Symbol();
  const current=()=>versionLock.current===lock&&nav===navigationEpoch.current&&identity===identityEpoch.current&&authorOwner.current===owner;
  const read=()=>readAuthorCourse(intent.course);
  const apply=async(item:Course,notice:string)=>{
   if(!current())return;
   setMine(previous=>previous.map(row=>row.id===item.id?item:row));setVersionPending(null);
   setNotice(notice);setEditorStep("structure");
   try{if(!await loadOutline(item))return;}
   catch(error){if(current())setNotice("Новая версия подтверждена. Откройте её из списка курсов, чтобы обновить программу.");}
  };
  versionLock.current=lock;setBusy(true);setNotice("");refreshEpoch.current++;
  let submitted=readOnly,rejected:unknown;
  try{
   if(!readOnly){
    const before=await read();if(!current())return;
    if(academyVersionDraftMatches(before,intent)){await apply(before,"Новая версия уже доступна.");return;}
    if(!academyVersionSourceStillCurrent(before,intent)){
     setMine(previous=>previous.map(row=>row.id===before.id?before:row));setNotice("Версия курса изменилась. Выберите актуальный курс повторно.");return;
    }
    submitted=true;setVersionPending(intent);
    try{
     const response=await api<unknown>(`/v1/academy/courses/${intent.course}/versions`,{},{"X-Academy-Identity":owner,"X-Academy-Source-Version":intent.source},AbortSignal.timeout(15000),"error");
     if(!current())return;
     const ackVersion=academyVersionAcknowledgement(response,intent);
     if(ackVersion){intent={...intent,ackVersion};setVersionPending(intent);}
    }catch(error){
     if(!current())return;
     if(academyAuthorityRejected(error,true))throw error;
     if([400,409,422].includes((error as {status?:number})?.status??0))rejected=error;
    }
   }
   const actual=await read();if(!current())return;
   if(academyVersionDraftMatches(actual,intent)){
    await apply(actual,intent.ackVersion?"Новая версия создана и подтверждена сервером.":"Новая версия найдена. Повторное создание не требуется.");
   }else if(!academyVersionSourceStillCurrent(actual,intent)){
    // A different current version is not a receipt for this command.
    setMine(previous=>previous.map(row=>row.id===actual.id?actual:row));setVersionPending(null);setNotice("Версия курса изменилась. Откройте её из актуального списка.");
   }else if(rejected){
    setVersionPending(null);setNotice("Создание новой версии отклонено сервером. Проверьте курс перед новой попыткой.");
   }else{
    setNotice("Создание пока не подтверждено. Проверьте новую версию без повторной записи.");
   }
  }catch(error){
   if(!current())return;
   if(academyAuthorityRejected(error,true)){invalidateIdentityViews();return;}
   if(submitted)setNotice("Создание пока не подтверждено. Проверьте новую версию без повторной записи.");
   else setNotice("Не удалось подтвердить опубликованную версию. Новая версия не создавалась.");
  }finally{if(versionLock.current===lock){versionLock.current=null;setBusy(false);}}
 }
 async function loadAuthorCoursePage(after:string,previous:string[]){
  const owner=authorOwner.current,epoch=identityEpoch.current;if(!owner)throw Error("Владелец авторских курсов не подтверждён.");
  const refreshID=++refreshEpoch.current;
  try{
   const page=requireAcademyAuthorCoursePage<Course>(await api<unknown>(academyAuthorCoursePagePath(after),undefined,{"X-Academy-Identity":owner}),owner);
   if(epoch!==identityEpoch.current||refreshID!==refreshEpoch.current)return;
   authorAfter.current=after;setAuthorPrevious(previous);setAuthorNext(page.next_cursor??"");setMine(page.courses);setOwnedCoursesError("");
  }catch(error){if(epoch===identityEpoch.current&&academyAuthorityRejected(error,true))invalidateIdentityViews();throw error;}
 }
 // Open a specific course from the specialist workspace without creating a duplicate.
 // The canonical my-courses response is the only source of selectable identities.
 useEffect(()=>{
  if(!ownedCoursesLoaded||openedDeepLink||ownedCoursesError)return;
  const params=new URLSearchParams(window.location.search);
  if(params.get("tab")!=="courses"||!params.get("course_id")||!params.get("version_id"))return;
  setOpenedDeepLink(true);
  const id=params.get("course_id")!,version=params.get("version_id")!;
  void readAuthorCourse(id).then(selected=>{
   if(selected.version_id!==version)throw Error("Версия курса изменилась.");
   return loadOutline(selected);
  }).catch(()=>setNotice("Курс или версия не подтверждены текущим аккаунтом. Выберите курс из списка."));
 },[ownedCoursesLoaded,openedDeepLink,ownedCoursesError,loadOutline,readAuthorCourse]);
 // Resume a verified author's draft directly after the OAuth callback.
 // A missing course/version pair is not an error when exactly one draft exists.
 useEffect(()=>{
  const params=new URLSearchParams(window.location.search);
  const cloudError=params.get("cloud_error");
  if(params.get("cloud_connected")!=="yandex"&&cloudError!=="denied"&&cloudError!=="failed")return;
  if(!ownedCoursesLoaded||ownedCoursesError)return;
  const callbackKey=window.location.search;
  if(consumedCloudCallback.current===callbackKey)return;
  consumedCloudCallback.current=callbackKey;
  const errorNotice=cloudError==="denied"
   ? "Доступ к Яндекс Диску не предоставлен. Чтобы добавить видео, нажмите «Подключить Яндекс Диск» и подтвердите доступ."
   : cloudError==="failed"?"Яндекс не завершил подключение Диска. Повторите подключение чуть позже.":"";
  const drafts=mine.filter(c=>c.state==="DRAFT");
  const courseId=params.get("course_id"),versionId=params.get("version_id");
  let cancelled=false;
  const selected=courseId&&versionId
   ?readAuthorCourse(courseId).then(c=>c.state==="DRAFT"&&c.version_id===versionId?c:undefined)
   :Promise.resolve(drafts.length===1&&!authorNext?drafts[0]:undefined);
  void selected.then(async course=>{
   if(cancelled)return;
   if(!course){
    setNotice(errorNotice||"Яндекс Диск подключён. Выберите нужный черновик ниже.");return;
   }
   const opened=await loadOutline(course);if(cancelled||!opened)return;
   setEditorStep("media");setNotice(errorNotice||"Яндекс Диск подключён. Открываем ваши видео...");
   window.requestAnimationFrame(()=>document.getElementById("academy-media-editor")?.scrollIntoView({behavior:"smooth",block:"start"}));
  }).catch(()=>{if(!cancelled)setNotice(errorNotice||"Не удалось подтвердить курс. Выберите нужный черновик ниже.");});
  return ()=>{cancelled=true};
 },[mine,authorNext,loadOutline,readAuthorCourse,ownedCoursesLoaded,ownedCoursesError]);
 async function loadEnrollmentPage(after:string){
  const epoch=identityEpoch.current,owner=enrollmentOwner.current;if(!owner)throw Error("Владелец истории обучения не подтверждён.");
  const page=await api<unknown>(academyEnrollmentPagePath(after),undefined,{"X-Academy-Identity":owner}).then(value=>requireAcademyEnrollmentPage<Enrollment>(value,owner)).catch(error=>{if(academyAuthorityRejected(error,true))invalidateIdentityViews();throw error;});
  if(epoch!==identityEpoch.current)throw Error("Сессия изменена.");setEnrollments(page.enrollments);setEnrollmentNext(page.next_cursor??"");enrollmentAfter.current=after;
 }
 async function loadCertificatePage(after:string){
  const owner=certificateOwner.current,epoch=++certificateEpoch.current,identity=identityEpoch.current;
  if(!owner)throw Error("Владелец истории сертификатов не подтверждён.");
  try{
   const page=requireAcademyCertificatePage(await api<unknown>(academyCertificatePagePath(after),undefined,{"X-Academy-Identity":owner}),owner,after);
   if(epoch!==certificateEpoch.current||identity!==identityEpoch.current||document.visibilityState!=="visible")throw Error("Сессия изменена.");
   certificateAfter.current=after;setCertificates(page.certificates);setCertificateNext(page.next_cursor??"");setCertificatesUnavailable(false);
  }catch(error){if(epoch===certificateEpoch.current){if(academyAuthorityRejected(error,true))invalidateIdentityViews();else clearCertificateHistory();}throw error;}
 }
 async function readOwnedCertificate(enrollmentID:string,owner=enrollmentOwner.current){
  if(!owner)throw Error("Владелец сертификата не подтверждён.");
  return requireAcademyOwnedCertificate(await api<unknown>(academyEnrollmentCertificatePath(enrollmentID),undefined,{"X-Academy-Identity":owner}),owner,enrollmentID);
 }
 async function openCertificate(selected:AcademyLearnerCertificate){
  const owner=certificateOwner.current??enrollmentOwner.current,epoch=certificateEpoch.current,identity=identityEpoch.current,navigation=navigationEpoch.current;
  if(!owner)return;
  const current=()=>epoch===certificateEpoch.current&&identity===identityEpoch.current&&navigation===navigationEpoch.current&&document.visibilityState==="visible";
  try{
   const result=await academyReadVerificationPath(selected,owner,current,(path,headers)=>api<unknown>(path,undefined,headers));
   if(!result||!current())return;
   window.location.assign(result.path);
  }catch(error){if(current()){if(academyAuthorityRejected(error,true))invalidateIdentityViews();else clearCertificateHistory();setNotice("Не удалось подтвердить доступ к сертификату. Обновите историю.");}}
 }
 async function readLearningProjection(item:Enrollment){
  const owner=enrollmentOwner.current??certificateOwner.current;
  const current=requireAcademyEnrollmentPage<Enrollment>(await api<unknown>(academyEnrollmentPagePath("",item.id),undefined,owner?{"X-Academy-Identity":owner}:undefined),owner,item.id);
  const enrolled=requireAcademyCurrentEnrollment(current,item),cohortOwner=current.identity_id;
  const data=await readAcademyLearning<Lesson,LearnerAttempt,LearnerAppeal,Cohort>(enrolled.id,
   <T,>(path:string)=>api<T>(path,undefined,path.endsWith("/cohorts")&&cohortOwner?{"X-Academy-Identity":cohortOwner}:undefined).then(value=>{if(path.endsWith("/cohorts")&&cohortOwner&&(value as {identity_id?:string})?.identity_id!==undefined)requireAcademyCohortPage(value,{owner:cohortOwner,enrollment:enrolled.id,version:enrolled.version_id});return value;}));
  const latest=requireAcademyEnrollmentPage<Enrollment>(await api<unknown>(academyEnrollmentPagePath("",enrolled.id),undefined,current.identity_id?{"X-Academy-Identity":current.identity_id}:undefined),current.identity_id,enrolled.id);
  const verified=requireAcademyCurrentEnrollment(latest,enrolled);
  return {...data,enrolled:verified,enrollments:latest.enrollments,progress:latest.progress??null,owner:latest.identity_id};
 }
 type LearningProjection=Awaited<ReturnType<typeof readLearningProjection>>;
 function applyLearning(result:LearningProjection){
  const {enrolled,enrollments:current,lessons:data,history:historyResult,review:appealList,groups:cohortResult}=result;
  if(result.owner)enrollmentOwner.current=result.owner;setEnrollments(existing=>academyMergeExactEnrollment(existing,current));setEnrollmentProgress(result.progress);setView("learning");setActiveEnrollment(enrolled);setCourse(null);setCertificate(null);
  setLessons(data);setLearnerAttempts(historyResult.items);setAttemptHistoryError(!historyResult.ok);
  setLearnerAppeals(appealList.items);setModules([]);
  setCohorts(cohortResult.items);setCohortNext(cohortResult.nextCursor??"");setCohortPrevious([]);cohortCursor.current="";setCohortError(!cohortResult.ok);setAppealError(!appealList.ok);
 }
 const assessmentRequest=(path:string,body:unknown|undefined,owner:string)=>api<unknown>(path,body,{"X-Academy-Identity":owner},AbortSignal.timeout(15000));
 async function changeCohortPage(item:Enrollment,after:string,previous:string[]){
  const owner=enrollmentOwner.current,epoch=projectionEpoch.current;if(!owner||assessmentLock.current)return;
  assessmentLock.current=true;setBusy(true);
  try{const page=await readAcademyCohortPage(assessmentRequest,{owner,enrollment:item.id,version:item.version_id},after);
   if(epoch===projectionEpoch.current&&owner===enrollmentOwner.current){setCohorts(page.cohorts);setCohortNext(page.next_cursor??"");setCohortPrevious(previous);cohortCursor.current=after;setCohortError(false);}
  }catch(error){if(epoch===projectionEpoch.current){if(academyAuthorityRejected(error,true))closeChangedLearning(error);else setCohortError(true);}}
  finally{assessmentLock.current=false;setBusy(false);}
 }
 async function joinExactCohort(item:Enrollment,id:string){
  const owner=enrollmentOwner.current,epoch=projectionEpoch.current;if(!owner||assessmentLock.current)return;
  const readOnly=cohortPending.includes(id);assessmentLock.current=true;setBusy(true);
  setCohortPending(old=>old.includes(id)?old:[...old,id]);
  try{const row=await confirmAcademyCohortJoin(assessmentRequest,{owner,enrollment:item.id,version:item.version_id},id,readOnly);
   if(epoch===projectionEpoch.current&&owner===enrollmentOwner.current){setCohorts(old=>old.map(h=>h.id===id?row:h));setCohortPending(old=>old.filter(x=>x!==id));setNotice(row.is_member?"Зачисление в поток подтверждено.":"Запись в поток не подтверждена сервером.");}
  }catch(error){if(epoch===projectionEpoch.current){if(academyAuthorityRejected(error,true))closeChangedLearning(error);else setNotice("Запись в поток ещё не подтверждена. Проверьте её без повторной записи.");}}
  finally{assessmentLock.current=false;setBusy(false);}
 }
 function mergeAssessment(snapshot:AssessmentSnapshot){
  setAssessmentExact(previous=>({...previous,[snapshot.lesson_id]:snapshot}));
  setLearnerAttempts(previous=>[...previous.filter(a=>a.lesson_id!==snapshot.lesson_id),...snapshot.attempts]);
  const ids=new Set(snapshot.attempts.map(a=>a.id));setLearnerAppeals(previous=>[...previous.filter(a=>!ids.has(a.attempt_id)),...snapshot.appeals]);
 }
 function exactAssessment(item:Enrollment,lesson:string){
  const value=assessmentExact[lesson];return value&&value.identity_id===enrollmentOwner.current&&value.enrollment_id===item.id?value:undefined;
 }
 async function refreshAssessment(item:Enrollment,lesson:string){
  const epoch=projectionEpoch.current,owner=enrollmentOwner.current;if(!owner||assessmentLock.current)return;
  assessmentLock.current=true;setBusy(true);try{
   const snapshot=await readAssessment(assessmentRequest,owner,item.id,lesson);
   if(epoch===projectionEpoch.current&&owner===enrollmentOwner.current)mergeAssessment(snapshot);
  }catch(error){if(epoch===projectionEpoch.current){if(academyAuthorityRejected(error,true))closeChangedLearning(error);else setNotice("Не удалось подтвердить историю задания.");}}
  finally{assessmentLock.current=false;setBusy(false);}
 }
 async function submitExactAssessment(item:Enrollment,lesson:string){
  if(assessmentLock.current)return;const snapshot=exactAssessment(item,lesson),owner=enrollmentOwner.current;
  if(!snapshot||!owner)return;
  const epoch=projectionEpoch.current,current=()=>epoch===projectionEpoch.current&&owner===enrollmentOwner.current;
  let intent=assessmentPending[lesson];
  try{if(!intent||intent.owner!==owner||intent.enrollment!==item.id)intent=createAssessmentIntent(snapshot,attemptResponse[lesson]||"");}
  catch(error){setNotice(error instanceof Error?error.message:"Новая попытка недоступна.");return;}
  setAssessmentPending(previous=>({...previous,[lesson]:intent}));setAssessmentConflicts(previous=>({...previous,[lesson]:false}));assessmentLock.current=true;setBusy(true);
  try{
   const result=await confirmAssessment(assessmentRequest,intent);if(!current())return;mergeAssessment(result.snapshot);
   setAssessmentPending(previous=>{const next={...previous};delete next[lesson];return next;});setAttemptResponse(previous=>({...previous,[lesson]:""}));
   setNotice(result.confirmed.result==="PENDING"?"Работа отправлена на проверку.":result.confirmed.result==="FAILED"?"Предыдущая попытка найдена. Она уже проверена и не зачтена.":"Предыдущая попытка найдена и зачтена.");
  }catch(error){if(!current())return;if(academyAuthorityRejected(error,true))closeChangedLearning(error);else if((error as {status?:number})?.status===409){setAssessmentConflicts(previous=>({...previous,[lesson]:true}));setNotice("Сервер отклонил повтор. Проверьте конфликт и точный номер попытки, прежде чем начинать новую.");}else setNotice("Отправка не подтверждена. Повторите подтверждение той же попытки, не создавая новую.");}
  finally{assessmentLock.current=false;setBusy(false);}
 }
 async function resolveAssessmentConflict(item:Enrollment,lesson:string){
  const owner=enrollmentOwner.current,intent=assessmentPending[lesson];
  if(!owner||!intent||intent.owner!==owner||intent.enrollment!==item.id||!assessmentConflicts[lesson]||assessmentLock.current)return;
  const epoch=projectionEpoch.current,current=()=>epoch===projectionEpoch.current&&owner===enrollmentOwner.current;
  assessmentLock.current=true;setBusy(true);
  try{const result=await reconcileAssessmentConflict(assessmentRequest,intent);if(!current())return;mergeAssessment(result.snapshot);
   if(!result.occupied){setNotice("Эта попытка пока не найдена. Повторная отправка не выполнялась.");return;}
   setAssessmentPending(previous=>{const next={...previous};delete next[lesson];return next;});
   setAssessmentConflicts(previous=>({...previous,[lesson]:false}));setAttemptResponse(previous=>({...previous,[lesson]:""}));
   setNotice("Номер попытки уже занят. Ваш повтор не подтверждён как та же работа; новая попытка не создана. Проверьте результат перед отдельной новой отправкой.");
  }catch(error){if(current()){if(academyAuthorityRejected(error,true))closeChangedLearning(error);else setNotice("Конфликт не подтверждён. Новая попытка не создана.");}}
  finally{assessmentLock.current=false;setBusy(false);}
 }
 async function submitExactAppeal(item:Enrollment,lesson:string,attempt:string,reason:string){
  const snapshot=exactAssessment(item,lesson),owner=enrollmentOwner.current,epoch=projectionEpoch.current;
  if(!snapshot||!owner||assessmentLock.current)return;assessmentLock.current=true;setBusy(true);
  try{const result=await confirmAssessmentAppeal(assessmentRequest,snapshot,attempt,reason);
   if(epoch===projectionEpoch.current&&owner===enrollmentOwner.current){mergeAssessment(result.snapshot);setNotice("Апелляция подана.");}
  }catch(error){if(epoch===projectionEpoch.current){if(academyAuthorityRejected(error,true))closeChangedLearning(error);else setNotice("Апелляция ещё не подтверждена. Проверьте историю задания.");}}
  finally{assessmentLock.current=false;setBusy(false);}
 }
 async function loadLearning(item:Enrollment){
  if(!academyEnrollmentIsActive(item)){invalidateProjection();throw new Error("Доступ к обучению не подтверждён.");}
  const epoch=++projectionEpoch.current,identity=identityEpoch.current;
  projection.current={kind:"learner",id:item.id,version:item.version_id};
  const current=()=>epoch===projectionEpoch.current&&identity===identityEpoch.current;
  setActiveEnrollment(null);setLessons([]);setCertificate(null);setEnrollmentProgress(null);setLearnerAttempts([]);setLearnerAppeals([]);setCohorts([]);setCohortNext("");setCohortPrevious([]);setCohortPending([]);cohortCursor.current="";
  const result=await readLearningProjection(item).catch(error=>{
   if(!current())return null;
   closeChangedLearning(error);
   setAttemptHistoryError(false);setCohortError(false);setAppealError(false);
   throw error;
  });
  if(!result||!current())return null;
  applyLearning(result);
  if(result.enrolled.state==="COMPLETED"){
   try{
    const credential=await readOwnedCertificate(item.id,result.owner);
    if(!current())return null;
    const verified=academyCompletionCertificate(item,result,credential);
    setCertificate(verified);
    if(!verified)setNotice("Действующий сертификат завершённого курса пока не подтверждён. Проверьте историю сертификатов.");
   }catch(error){
    if(!current())return null;
    if(academyAuthorityRejected(error)){invalidateIdentityViews();return null;}
    setNotice("Не удалось подтвердить сертификат. Повторите проверку, не завершая курс повторно.");
   }
  }
  return result;
 }
 async function completeLesson(item:Enrollment,lesson:Lesson){
  const owner=enrollmentOwner.current;if(!owner||completionLock.current||!(lesson.kind==="READING"||lesson.kind==="VIDEO"))return;
  completionLock.current=true;setBusy(true);setNotice("");
  const epoch=projectionEpoch.current,identity=identityEpoch.current,navigation=navigationEpoch.current;
  const current=()=>epoch===projectionEpoch.current&&identity===identityEpoch.current&&navigation===navigationEpoch.current&&projection.current?.kind==="learner"&&projection.current.id===item.id&&projection.current.version===item.version_id;
  try{
   const result=await confirmAcademyLesson(owner,item,{id:lesson.id,kind:lesson.kind},current,()=>readLearningProjection(item),(path,expected)=>api<unknown>(path,{},{"X-Academy-Identity":expected},AbortSignal.timeout(15000),"error"));
   if(!result||!current())return;
   applyLearning(result.projection);
   setNotice(result.confirmed?(lesson.kind==="VIDEO"?"Изучение видеоматериалов подтверждено.":"Чтение подтверждено."):"Завершение урока ещё не подтверждено сервером.");
  }catch(error){if(current()){closeChangedLearning(error);setNotice("Не удалось подтвердить урок. Откройте актуальное обучение повторно.");}}
  finally{completionLock.current=false;setBusy(false);}
 }
 async function finishCourse(item:Enrollment,readOnly=false){
  if(completionLock.current||!enrollmentOwner.current)return;
  completionLock.current=true;setBusy(true);setNotice("");setCertificate(null);
  const epoch=projectionEpoch.current,identity=identityEpoch.current,navigation=navigationEpoch.current;
  const current=()=>epoch===projectionEpoch.current&&identity===identityEpoch.current&&navigation===navigationEpoch.current&&
   projection.current?.kind==="learner"&&projection.current.id===item.id&&projection.current.version===item.version_id;
  try{
   if(readOnly){
    const readback=await readLearningProjection(item);
    if(!current())return;
    const credential=await readOwnedCertificate(item.id,readback.owner);
    if(!current())return;
    const verified=academyCompletionCertificate(item,readback,credential);
    applyLearning(readback);setCertificate(verified);
    setNotice(verified?"Сертификат подтверждён в APGIC.":"Действующий сертификат пока не подтверждён. Проверьте историю сертификатов.");
   }else{
    const result=await academyFinishWithReadback(item,current,
     ()=>api<unknown>(academyConfirmedCompletionPath(item.id),{},{"X-Academy-Identity":enrollmentOwner.current??""},AbortSignal.timeout(15000),"error"),
     ()=>readLearningProjection(item),()=>readOwnedCertificate(item.id));
    if(!result||!current())return;
    applyLearning(result.projection);setCertificate(result.certificate);
    setNotice(result.certificate?(result.recovered?"Сохранённое завершение найдено. Сертификат подтверждён без повторного выпуска.":"Курс завершён, сертификат подтверждён в APGIC."):
     "Завершение курса ещё не подтверждено сервером. Проверьте прогресс и сертификат.");
   }
   if(current())await refresh();
  }catch(error){
   if(!current())return;
   if(error instanceof AcademyEnrollmentChanged||academyAuthorityRejected(error,true))closeChangedLearning(error);
   else {invalidateProjection();setNotice("Не удалось подтвердить завершение курса. Повторите проверку сертификата или откройте курс снова.");}
  }finally{completionLock.current=false;setBusy(false);}
 }
 type DraftAttempt={title:string;description:string;requestID:string};
 async function openAcknowledgedDraft(created:Course,attempt:DraftAttempt,message:string){
  if(!created.id||!created.version_id||!created.product_id){
   setPendingDraft(attempt);
   setNotice("Сервер не вернул идентификатор созданного курса. Проверить сохранение можно безопасно тем же запросом.");
   return;
  }
  setPendingDraft(null);setConfirmedDraft(created);
  try{
   setEditorStep("structure");
   if(!await loadOutline(created))return;
   await refresh();
   // refresh() isolates failures rather than throwing. Never discard the
   // acknowledged ID unless the signed owner's list confirms it.
   const readback=await readAuthorCourse(created.id);
   if(readback.version_id!==created.version_id){
    throw Error("Черновик пока не появился в подтверждённом списке автора");
   }
   setConfirmedDraft(null);
   setNotice(message);
  }catch(error){
   setCourse(null);
   setNotice("Курс уже создан и сохранён. Нажмите «Открыть созданный курс» ниже. "+String(error));
  }
 }
 async function verifyDraft(){
  if(!pendingDraft||busy)return;
  const attempt=pendingDraft;
  setBusy(true);setNotice("");
  try{
   // No title-based matching or second create path: replay one canonical
   // owner-bound request. PostgreSQL returns the original IDs atomically.
   const created=await api<Course>("/v1/academy/drafts",{
    title:attempt.title,description:attempt.description,request_id:attempt.requestID});
   await openAcknowledgedDraft(created,attempt,"Черновик найден и открыт без дублирования.");
  }catch(error){
   // The original request may already have committed; even a later 401
   // cannot prove it was not saved. Keep the owner-bound request identity.
   if((error as {status?:number})?.status===401)setAuthorSessionMissing(true);
   setNotice("Не удалось проверить сохранение. Исходный запрос сохранён без повторного создания: "+
    (error instanceof Error?error.message:String(error)));
  }finally{setBusy(false)}
 }
 async function startAuthorSession(){
  if(busy)return;
  setBusy(true);setNotice("");
  try{
   await api<{session_ready:boolean}>("/v1/academy/session/start",{});
   window.dispatchEvent(new Event("apgic:client-session-established"));
   await refresh();
   setNotice("Сессия автора создана. Теперь нажмите «Создать курс».");
  }catch(error){setNotice("Не удалось начать новую сессию: "+(error instanceof Error?error.message:String(error)))}
  finally{setBusy(false)}
 }
 async function createCourse(event:FormEvent){
  event.preventDefault();
  if(busy||pendingDraft||confirmedDraft||authorSessionMissing||title.trim().length<1)return;
  setBusy(true);setNotice("");
  const requested:DraftAttempt={title:title.trim(),description,requestID:crypto.randomUUID()};
  const body={title:requested.title,description:requested.description,request_id:requested.requestID};
  try{
   let created:Course;
   try{
    created=await api<Course>("/v1/academy/drafts",body);
   }catch(error){
    if(draftWriteWasRejected(error)){
     if((error as {status?:number}).status===401)setAuthorSessionMissing(true);
     setNotice("Курс не был создан: "+(error instanceof Error?error.message:"Сервер отклонил запрос")+
      ". Проверьте вход в аккаунт и повторите сохранение.");
     return;
    }
    // A reply might be lost after COMMIT; retry the *same* request key
    // exactly once. The server returns the existing private draft.
    try{
     created=await api<Course>("/v1/academy/drafts",body);
    }catch(retryError){
     if((retryError as {status?:number})?.status===401)setAuthorSessionMissing(true);
     // A previous ambiguous write might have committed even if this
     // readback/retry is rejected. Retain its key until proven otherwise.
     setPendingDraft(requested);
     setNotice("Ответ сервера не получен. Проверить тот же запрос без риска дубликата можно ниже.");
     return;
    }
   }
   await openAcknowledgedDraft(created,requested,"Черновик курса сохранён.");
  }finally{setBusy(false)}
 }
 async function publishCurriculum(readOnly:boolean){
  if(!course||course.state!=="DRAFT"||publicationLock.current||busy)return;
  if(!readOnly&&!rightsSource.trim()){
   setPublishError("Укажите источник материалов. Подойдёт любое непустое название, даже «№1».");
   rightsInputRef.current?.scrollIntoView({behavior:"smooth",block:"center"});rightsInputRef.current?.focus({preventScroll:true});return;
  }
  if(!readOnly&&!rightsAgreed){setPublishError("Поставьте отметку «Подтверждаю авторство и право публикации» выше.");return;}
  const selected=course,owner=authorOwner.current;
  if(!owner){setPublishError("Владелец авторских курсов не подтверждён.");return;}
  const scope={owner,course:selected.id,version:selected.version_id},epoch=projectionEpoch.current,identity=identityEpoch.current;
  const current=()=>epoch===projectionEpoch.current&&identity===identityEpoch.current&&authorOwner.current===owner&&projection.current?.kind==="author"&&projection.current.id===scope.course&&projection.current.version===scope.version;
  if(!current()||(readOnly&&(!publicationPending||publicationPending.owner!==scope.owner||publicationPending.course!==scope.course||publicationPending.version!==scope.version)))return;
  publicationLock.current=true;setBusy(true);setPublishError("");setNotice("");
  const request=(path:string,body:unknown|undefined,headers:Record<string,string>)=>api<unknown>(path,body,headers,AbortSignal.timeout(15000),"error");
  let publicationRequested=readOnly;
  try{
   let result=await readAcademyPublication(request,scope);
   if(!current())return;
   if(!readOnly&&result.state==="DRAFT"){
    const stored=await confirmAcademyOriginalRights(request,scope,rightsSource,current);
    if(!stored||!current())return;
    if(!stored.confirmed||!stored.provenance_ref){setRightsRecorded(false);throw Error("Права не подтверждены для текущего содержания.");}
    setRightsSource(stored.provenance_ref);setRightsRecorded(true);
    setPublicationPending(scope);publicationRequested=true;
    result=await confirmAcademyPublication(request,scope);
   }
   if(!current())return;
   setPublicationPending(null);
   if(result.state!=="PUBLISHED"){
    setPublishError(result.state==="DRAFT"?"Публикация не подтверждена: версия пока черновик. Можно отправить запрос повторно.":"Эта версия больше не опубликована. Откройте актуальную версию курса.");return;
   }
   setMine(previous=>previous.map(item=>item.id===selected.id&&item.version_id===selected.version_id?{...item,state:"PUBLISHED"}:item));
   setCourse(null);setNotice("Курс опубликован. Настройки доступа и цены можно изменить отдельно.");window.scrollTo({top:0,behavior:"smooth"});
   void refresh().catch(()=>{if(identity===identityEpoch.current)setNotice("Курс опубликован. Не удалось обновить список — откройте «Мои курсы».");});
  }catch(error){
   if(!current())return;
   const code=(error as {status?:number})?.status;
   if(code===401||code===403){invalidateIdentityViews();return;}
   if(!publicationRequested){setPublicationPending(null);setRightsRecorded(false);setPublishError("Подготовка публикации пока не подтверждена. Проверьте права и точную версию курса перед повторным запросом.");return;}
   if(code===400||code===409||code===422){setPublicationPending(null);setPublishError("Публикация не выполнена: "+(error instanceof Error?error.message:"Проверьте содержание курса."));}
   else{setPublishError("Публикация пока не подтверждена. Проверьте состояние точной версии без повторной записи.");setPublicationPending(scope);}
  }finally{publicationLock.current=false;setBusy(false);}
 }
 async function commitCurriculum(module:string,input:CurriculumInput,readOnly=false,retry=false){
  if(curriculumLock.current||!course||course.state!=="DRAFT"||!authorOwner.current){setNotice("Подтвердите текущий кабинет автора.");return;}
  const selected=course,owner=authorOwner.current,epoch=projectionEpoch.current,identity=identityEpoch.current;
  const current=()=>epoch===projectionEpoch.current&&identity===identityEpoch.current&&authorOwner.current===owner&&projection.current?.kind==="author"&&projection.current.version===selected.version_id&&document.visibilityState==="visible";
  let intent=curriculumPending;
  try{if(!intent){if(readOnly||retry)return;intent=curriculumIntent(owner,selected.id,selected.version_id,module,crypto.randomUUID(),input);}
   if(intent.owner!==owner||intent.course!==selected.id||intent.version!==selected.version_id||!current())return;
  }catch(error){setNotice(error instanceof Error?error.message:"Проверьте материал.");return;}
  if(curriculumPending&&(!readOnly&&!retry||curriculumPending.confirmedItemID&&!readOnly))return;
  const lock=Symbol();curriculumLock.current=lock;setBusy(true);setCurriculumPending(intent);setNotice("");
  try{const item=await confirmCurriculum(intent,(path,body,headers)=>api<unknown>(path,body,headers,AbortSignal.timeout(15000),"error"),current,readOnly);
   if(!item||!current())return;
   if(intent.confirmedItemID&&intent.confirmedItemID!==item.id)throw Error("Сохранённый материал не совпадает с прежним подтверждением.");
   // The exact receipt has already been confirmed. Keep the same intent
   // until the ordinary author outline includes that committed material.
   // Reloading the whole editor here would destroy recovery on a failed GET.
   intent={...intent,confirmedItemID:item.id};setCurriculumPending(intent);
   const outline=await api<AuthorOutline>(`/v1/academy/courses/${selected.id}/versions/${selected.version_id}/outline`,undefined,{"X-Academy-Identity":owner},AbortSignal.timeout(15000),"error");
   if(!current())return;
   if(!academyAuthorOutlineIsValid(selected.version_id,outline))throw Error("Не удалось подтвердить программу курса.");
   if(outline.state!=="DRAFT"){
    invalidateProjection();setNotice("Материал был сохранён, но версия курса изменилась. Откройте актуальный курс.");void refresh();return;
   }
   const visible=intent.module?outline.lessons.some(lesson=>lesson.id===item.id&&lesson.module_id===intent!.module&&lesson.kind===item.kind&&lesson.title===item.title&&lesson.ordinal===item.ordinal):
    outline.modules.some(module=>module.id===item.id&&module.version_id===selected.version_id&&module.title===item.title&&module.ordinal===item.ordinal);
   if(!visible)throw Error("Сохранённый материал пока не найден в актуальной программе.");
   authorOutline.current=outline;setModules(outline.modules);setLessons(outline.lessons);setCurriculumPending(null);
   if(!intent.module){setModuleTitle("");setModuleID(item.id);setStructureAction("lesson");setNotice("Модуль добавлен и подтверждён сервером. Теперь создайте первый урок.");}
   else{setLessonTitle("");setLessonBody("");setModuleID(intent.module);setStructureAction("overview");setNotice("Урок добавлен и подтверждён сервером.");
    if(item.kind==="VIDEO"){setEditorStep("media");setFocusedVideoLessonID(item.id);window.requestAnimationFrame(()=>document.getElementById("academy-media-editor")?.scrollIntoView({behavior:"smooth",block:"start"}));}}
  }catch(error){if(!current())return;const code=(error as {status?:number})?.status;if(code===401||code===403){invalidateIdentityViews();return;}
   if(intent.confirmedItemID){
    if(code===404){invalidateProjection();setNotice("Материал был сохранён, но доступ к версии курса больше не подтверждён.");return;}
    setNotice("Материал сохранён. Программа курса пока не подтверждена. Обновите её без повторной записи.");return;
   }
   if(!readOnly&&!retry&&(code===400||code===409||code===422)){setCurriculumPending(null);setNotice("Материал не сохранён. Обновите программу курса перед новым запросом.");return;}
   setNotice("Сохранение материала пока не подтверждено. Проверьте то же сохранение или повторите только тот же запрос.");
  }finally{if(curriculumLock.current===lock){curriculumLock.current=null;setBusy(false);}}
 }
 async function addModule(event:FormEvent){event.preventDefault();await commitCurriculum("",{title:moduleTitle,ordinal:Math.max(0,...modules.map(m=>m.ordinal))+1});}
 async function addLesson(event:FormEvent){event.preventDefault();if(!moduleID)return;await commitCurriculum(moduleID,{title:lessonTitle,ordinal:Math.max(0,...lessons.filter(x=>x.module_id===moduleID).map(x=>x.ordinal))+1,kind:lessonKind,body:lessonKind==="READING"?lessonBody:"",passing_score:lessonKind==="ASSESSMENT"?passingScore:0,rubric_version:lessonKind==="ASSESSMENT"?"human-review-v1":""});}
 function navigate(next:typeof view){navigationEpoch.current++;invalidateProjection();setAttemptID("");setReviewPending(null);setEvaluationEvidence("");setView(next);}
 async function openAuthorPreview(selected:Course,lessonID?:string){
  setBusy(true);setNotice("");setEditorStep("structure");
  try{
   if(!await loadOutline(selected))return;
   setPreviewLessonID(lessonID||"");
   setEditorStep("preview");
  }catch(error){
   setNotice(error instanceof Error?error.message:"Не удалось открыть предпросмотр.");
  }finally{setBusy(false)}
 }
 return <main className="academy-workspace">
  <aside className="academy-sidebar" aria-label="Навигация Академии">
   <a className="academy-logo" href="/"><span className="academy-logo-mark">A</span><span>APGIC<small>Академия</small></span></a>
   <nav aria-label="Разделы кабинета">
    {([["home","Главная","⌂"],["courses","Мои курсы","▤"],["learning","Моё обучение","▷"],["catalog","Каталог","◈"],["reviews","Проверка работ","✓"],["reports","Ученики и продажи","▥"]] as const).map(([key,label,icon])=>
     <button type="button" key={key} aria-current={view===key?"page":undefined} className={view===key?"academy-nav-current":""} onClick={()=>navigate(key)}>
      <span aria-hidden="true">{icon}</span>{label}</button>)}
    <a href="/account">⚙　Мой аккаунт</a><a href="/organization">◇　Организация</a><a href="/specialist">○　Специалист</a>
   </nav>
  </aside>
  <div className="academy-main">
   <header className="academy-header">
    <div><p>APGIC / Академия</p><strong>{view==="home"?"Кабинет автора":view==="courses"?"Мои курсы":view==="learning"?"Моё обучение":view==="catalog"?"Каталог":view==="reviews"?"Проверка работ":"Ученики и продажи"}</strong></div>
    <button className="academy-blue-button" type="button" onClick={()=>{navigate("courses");setShowCreate(true)}}>＋ Создать курс</button>
   </header>
   {notice&&<p role="status" aria-live="polite" className="academy-notice">{notice}</p>}
   {view==="home"&&<div className="academy-home">
    <div className="academy-intro"><p>Ваше пространство</p><h1>Кабинет автора</h1><span>Курсы, ученики и результаты — всё под рукой.</span></div>
    <section className="academy-feature">
     <div className="academy-feature-art" aria-hidden="true">▶</div>
     <div><p className="academy-overline">ПРОДОЛЖИТЬ РАБОТУ</p>
      <h2>{mine.find(c=>c.state==="DRAFT")?.title||mine[0]?.title||"Создайте первый курс"}</h2>
      <p>{mine.some(c=>c.state==="DRAFT")?"Продолжите работу с сохранённым черновиком.":mine.length?"Все курсы опубликованы. Откройте существующий курс для просмотра или создайте новый черновик.":"Сначала название, затем уроки и видео. Всё по шагам."}</p>
      <button type="button" disabled={busy||Boolean(ownedCoursesError)} className="academy-blue-button" onClick={()=>{const draft=mine.find(c=>c.state==="DRAFT");if(draft){setEditorStep("structure");void act(()=>Promise.resolve(draft),loadOutline)}else{navigate("courses");setShowCreate(true)}}}>{mine.some(c=>c.state==="DRAFT")?"Продолжить редактирование":"Создать новый курс"} →</button>
     </div>
    </section>
    <div className="academy-home-grid">
     <section className="academy-home-card"><header><h2>Мои курсы</h2><button type="button" onClick={()=>navigate("courses")}>Все курсы →</button></header>
      {ownedCoursesError?<p role="alert">{ownedCoursesError}</p>:mine.length===0?<p>Курсов пока нет. Создайте первый курс.</p>:
       <ul>{mine.slice(0,3).map(c=><li key={c.id}><span><strong>{c.title}</strong><small>{c.state==="PUBLISHED"?"Опубликован":"Черновик"} · версия {c.version_no}</small></span>
        <button type="button" disabled={busy} onClick={()=>{setEditorStep("structure");void act(()=>Promise.resolve(c),loadOutline)}}>Открыть →</button>
       </li>)}</ul>}
     </section>
     <section className="academy-home-card"><header><h2>Быстрые действия</h2></header>
      <div className="academy-quick-grid">
       <button type="button" onClick={()=>navigate("courses")}>▤ К списку курсов</button>
       <button type="button" disabled={busy||!mine.some(x=>x.state==="DRAFT")}
        title={mine.some(x=>x.state==="DRAFT")?"Открыть видеоуроки черновика":"Видео добавляется только в черновик. Для опубликованного курса сначала создайте новую версию."}
        onClick={()=>{const draft=mine.find(x=>x.state==="DRAFT");if(draft){void act(()=>Promise.resolve(draft),async()=>{if(await loadOutline(draft))setEditorStep("media")})}}}>
        {mine.some(x=>x.state==="DRAFT")?"▷ Добавить видео":"▷ Видео: нужен черновик"}</button>
       <button type="button" onClick={()=>navigate("reviews")}>✓ Проверить работы</button>
       <button type="button" onClick={()=>navigate("reports")}>▥ Результаты курсов</button>
       <button type="button" disabled={busy||authorSessionMissing} onClick={()=>{
        if(!window.confirm("Отключить Яндекс Диск? Все ранее подтверждённые видео станут недоступны ученикам до повторной проверки после подключения."))return;
        void act(()=>api<{disconnected:boolean}>("/v1/academy/author/cloud/yandex/disconnect",{confirm:"DISCONNECT_YANDEX_DISK"}),()=>{
         setNotice("Яндекс Диск отключён. Старые видео больше не доступны ученикам; подключите Диск заново перед использованием видео.");
        });
       }}>Отключить Яндекс Диск</button>
      </div>
     </section>
    </div>
    <div className="academy-home-grid">
     <button type="button" className="academy-metric" onClick={()=>navigate("reports")}><strong>{authorReport?.totals?.enrollments??authorReport?.courses.reduce((sum,c)=>sum+c.enrollments,0)??"—"}</strong><span>Зачислений на курсы</span><small>{authorReport?.totals?"Все курсы":"Только доступная страница"} · Academy →</small></button>
     <button type="button" className="academy-metric" onClick={()=>navigate("reviews")}><strong>{authorReport?.totals?.pending_assessments??pendingReviews.length}</strong><span>{authorReport?.totals?"Работ на проверку":"Работ на этой странице"}</span><small>Открыть работы →</small></button>
    </div>
   </div>}
  {(view==="catalog"||view==="learning"||(view==="courses"&&!course))&&<section className="how-section academy-main-section">
   <h1>{view==="catalog"?"Каталог":view==="learning"?"Моё обучение":"Мои курсы"}</h1>
   <p>{view==="catalog"?"Выберите курс для обучения.":view==="learning"?"Продолжайте обучение и управляйте сертификатами.":"Выберите курс или создайте новый. Дальше — простой редактор по шагам."}</p>
   <div className="how-grid">
    {view==="catalog"&&<section className="panel"><h2>Доступные курсы</h2>
     <form role="search" onSubmit={event=>{event.preventDefault();try{const query=normalizeAcademyCatalogQuery(catalogQuery);if(catalogSelected){const url=new URL(window.location.href);url.hash="";window.history.replaceState(window.history.state,"",url);}void loadCatalog(query?{query}:{},[]);}catch(error){setCatalogError(error instanceof Error?error.message:"Некорректный поиск");}}}>
      <label htmlFor="academy-catalog-search">Поиск по названию или описанию курса</label>
      <input id="academy-catalog-search" type="search" value={catalogQuery} maxLength={100} onChange={event=>setCatalogQuery(event.target.value)} disabled={busy||catalogBusy}/>
      <button type="submit" disabled={busy||catalogBusy}>Найти курсы</button>
      {catalogSearch&&<button type="button" disabled={busy||catalogBusy} onClick={()=>{setCatalogQuery("");void loadCatalog({},[]);}}>Сбросить поиск</button>}
     </form>
     {catalogSearch&&<p role="status">Результаты поиска: {catalogSearch}</p>}
      {freePending&&<div role="status"><p>Зачисление на выбранную версию ещё не подтверждено.</p><button disabled={busy} type="button" onClick={()=>void startFreeEnrollment()}>Проверить зачисление</button><button disabled={busy} type="button" onClick={()=>{setFreePending(null);navigate("learning");void refresh();}}>Перейти в «Моё обучение»</button></div>}
     {catalogError?<p role="alert">Каталог временно недоступен: {catalogError}. Ваши курсы и обучения можно открыть отдельно.</p>:null}
     {catalogBusy&&<p role="status">Загружаем каталог…</p>}
     {!catalogBusy&&!catalogError&&catalog.length===0?<p>{catalogSearch?"По вашему запросу курсы не найдены.":"Опубликованных курсов пока нет."}</p>:catalog.map(c=>
      <article key={c.id} id={`course-${c.id}`}><h3>{c.title}</h3><p>{c.description}</p>
       <p>Версия {c.version_no}</p>
       {c.access_mode==="FREE"&&<p><strong>Бесплатно</strong> — автор открыл курс для свободного обучения.</p>}
       {c.access_mode==="PAID"&&<p><strong>{((c.price_minor||0)/100).toLocaleString("ru-RU")} ₽</strong> — платный курс специалиста.</p>}
       {c.access_mode==="FREE"&&!linkedOrder(c.id)?<button type="button" disabled={busy||freePending!==null} onClick={()=>void startFreeEnrollment(c)}>Начать бесплатно</button>:
        academyCanRequestEnrollment(c,verifiedCourseIDs)?
         <button type="button" disabled={busy} onClick={()=>void act(
         async()=>{const order=linkedOrder(c.id);if(order){
          const identity=identityEpoch.current,navigation=navigationEpoch.current;
          const current=()=>identity===identityEpoch.current&&navigation===navigationEpoch.current&&document.visibilityState==="visible"&&linkedOrder(c.id)===order;
          const owner=await readBankHistory(),detail=await readBankOrderDetail(order,owner.identity_id,undefined,c.id);
          if(!current())throw new Error("Проверка покупки прервана. Откройте актуальный заказ повторно.");
          const enrollment=await confirmPurchasedEnrollment(detail,c.id,owner.identity_id,current,
           input=>api<unknown>(input.path,input.body,input.headers,AbortSignal.timeout(15000)),
           (path,headers)=>api<unknown>(path,undefined,headers),
           async()=>{if(c.access_mode!=="PAID")throw Error("Выбранная версия курса недоступна.");return c.version_id;});
          if(!enrollment||!current())throw new Error("Состояние покупки изменилось. Проверьте раздел «Моё обучение».");
          return enrollment;
         }return api<Enrollment>(`/v1/academy/courses/${c.id}/enroll`,{});},
         async e=>{
          try {
           if(!await loadLearning(e))return;
           setNotice("Право на обучение подтверждено.");
          } catch {
           // Enrollment POST succeeded: a separate lesson read outage must
           // not be described as a failed enrollment or trigger another POST.
           setView("learning");
           setActiveEnrollment(null);
           setNotice("Зачисление подтверждено сервером, но уроки временно не открылись. Найдите курс в «Моём обучении» и нажмите «Продолжить» позже.");
          }
         })}>
         Начать обучение
        </button>:
        c.access_mode==="PAID"?
         <div>
          {(!purchaseStatuses[c.id]||purchaseStatuses[c.id].next_action==="CONTINUE_CHECKOUT")&&<button type="button" disabled={busy||checkoutBusy[c.id]} onClick={()=>void buyCourse(c)}>{purchaseStatuses[c.id]?"Продолжить оплату":"Купить курс"}</button>}
          <button type="button" disabled={busy||checkoutBusy[c.id]} onClick={()=>void buyCourse(c,true)}>Проверить статус покупки</button>
          {purchaseStatuses[c.id]&&<p>{bankOrderLabel(purchaseStatuses[c.id])}</p>}
          {checkoutProblem[c.id]&&<p role="alert">{checkoutProblem[c.id]}</p>}
          <p>Оплату выполняет внешний банк. APGIC не получает деньги. Доступ открывается только после подтверждения оплаты сервером.</p>
         </div>:
         <p>Автор ещё не открыл запись на этот курс.</p>}
      </article>)}
     {catalogPrevious.length>0&&<button type="button" disabled={busy||catalogBusy} onClick={()=>void loadCatalog({after:catalogPrevious.at(-1)||undefined,query:catalogSearch||undefined},catalogPrevious.slice(0,-1))}>Предыдущие страницы каталога</button>}
     {catalogNext&&<button type="button" disabled={busy||catalogBusy} onClick={()=>void loadCatalog({after:catalogNext,query:catalogSearch||undefined},[...catalogPrevious,catalogSelection.current?.after??""])}>Следующие курсы каталога</button>}
     <button type="button" disabled={busy||catalogBusy} onClick={()=>{if(catalogSelected){const url=new URL(window.location.href);url.hash="";window.history.replaceState(window.history.state,"",url);setCatalogQuery("");}void loadCatalog(catalogSearch?{query:catalogSearch}:{},[]);}}>{catalogSelected?"Весь каталог":"Обновить каталог"}</button>
     <AcademyPurchaseHistory onOrders={onPurchaseHistory} onSessionLost={invalidateIdentityViews}/>
     <p>Доступ предоставляется только по подтверждённому entitlement. Если покупки нет, платформа не создаёт фиктивную оплату.</p>
    </section>}
    {view==="learning"&&<section className="panel"><h2>Мои обучения</h2>
     <AcademyHistoryDownload/>
     <AcademyLearningNotifications key={identityEpoch.current}/>

     <section aria-label="Мои сертификаты">
      <h3>Мои сертификаты</h3>
      {certificatesUnavailable?<p role="alert">История сертификатов временно недоступна.</p>:
       certificates.length===0?<p>Выданных сертификатов пока нет.</p>:
       certificates.map(item=><p key={item.id}>
        {item.course_title} · версия {item.course_version} · сертификат {item.state==="REVOKED"?"отозван":"действует"} · доступ к урокам {item.learning_access_state==="ACTIVE"?"активен":"отозван"}.
        {" "}<button type="button" disabled={busy} onClick={()=>void act(()=>openCertificate(item),()=>{})}>Проверить сертификат</button>
       </p>)}
      {certificatePrevious.length>0&&<button type="button" disabled={busy} onClick={()=>void act(async()=>{await loadCertificatePage(certificatePrevious.at(-1)??"");setCertificatePrevious(stack=>stack.slice(0,-1));},()=>{})}>Более новые сертификаты</button>}
      {certificateNext&&<button type="button" disabled={busy} onClick={()=>void act(async()=>{const before=certificateAfter.current;await loadCertificatePage(certificateNext);setCertificatePrevious(stack=>[...stack,before]);},()=>{})}>Более ранние сертификаты</button>}
     </section>
     {learningError?<p role="alert">История обучения временно недоступна: {learningError}. Проверьте вход и повторите загрузку.</p>:enrollments.length===0?<p>Пока нет зачислений.</p>:enrollments.map(e=>
      <div key={e.id}><p>{e.course_title||"Курс"} · версия {e.version_no??"—"} · {e.state} · доступ {e.access_state??"неизвестен"}</p>
       <button disabled={busy||!academyEnrollmentIsActive(e)} onClick={()=>void act(
        ()=>loadLearning(e),()=>{})}>Продолжить</button>
      </div>)}
      {enrollmentPrevious.length>0&&<button type="button" disabled={busy} onClick={()=>void act(async()=>{const previous=enrollmentPrevious.at(-1)??"";await loadEnrollmentPage(previous);setEnrollmentPrevious(stack=>stack.slice(0,-1));},()=>{})}>Более новые обучения</button>}
     {enrollmentNext&&<button type="button" disabled={busy} onClick={()=>void act(async()=>{const before=enrollmentAfter.current;await loadEnrollmentPage(enrollmentNext);setEnrollmentPrevious(stack=>[...stack,before]);},()=>{})}>Более ранние обучения</button>}
    </section>}
    {view==="courses"&&!course&&showCreate&&<form id="academy-author" className="panel specialist-form" onSubmit={createCourse}>
     <h2>Создать курс</h2>
     <p>Сначала создайте содержание курса. Настройка организации, направления и продукта для продаж доступна отдельно — в едином кабинете организации.</p>
     <a className="academy-organization-link" href="/organization">Настроить организацию и продажи ↗</a>
     <label htmlFor="academy-title">Название курса</label>
     <input id="academy-title" value={title} onChange={e=>setTitle(e.target.value)} required minLength={1} maxLength={200} placeholder="Например: Гипноз с нуля"/>
     <label htmlFor="academy-description">Описание (необязательно)</label>
     <textarea id="academy-description" value={description} onChange={e=>setDescription(e.target.value)}/>
     {authorSessionMissing&&<div role="alert" className="academy-session-guide">
       <p>На этом устройстве нет сессии APGIC. Чтобы сохранить курс в существующем аккаунте, сначала <a href="/account">подключите это устройство к своему аккаунту</a>.</p>
       <p>Если у вас ещё нет аккаунта с курсами, можно явно начать новый. Он не объединится с прежними курсами другого аккаунта.</p>
       <button type="button" disabled={busy} onClick={()=>void startAuthorSession()}>Начать новый аккаунт автора</button>
      </div>}
      <button className="academy-blue-button" disabled={busy||pendingDraft!==null||confirmedDraft!==null||authorSessionMissing||title.trim().length<1}>Создать курс</button>
     {pendingDraft&&<div role="alert" className="academy-draft-recovery">
       <strong>Не удалось подтвердить сохранение курса.</strong>
       <p>Повторное создание временно заблокировано, чтобы не дублировать курс. Кнопка ниже проверит сохранение и безопасно повторит тот же запрос при необходимости.</p>
       <button className="academy-draft-check" type="button" disabled={busy} onClick={()=>void verifyDraft()}>Проверить сохранение черновика</button>
      </div>}
     {confirmedDraft&&!pendingDraft&&<div role="status" className="academy-draft-recovery">
       <strong>«{confirmedDraft.title}» создан.</strong>
       <p>Повторно создавать курс не нужно — достаточно открыть существующий черновик.</p>
       <button className="academy-draft-check" type="button" disabled={busy} onClick={()=>void act(
        ()=>Promise.resolve(confirmedDraft),async selected=>{if(await loadOutline(selected))setConfirmedDraft(null)})}>Открыть созданный курс</button>
      </div>}
    </form>}
   </div>
  </section>}
  {view==="courses"&&!course&&<section className="how-section academy-course-list">
   <div className="academy-section-top"><h2>Ваши курсы</h2><button type="button" onClick={()=>setShowCreate(x=>!x)}>{showCreate?"Скрыть создание":"+ Новый курс"}</button></div>
   <p><a href="/account">Войти в тот же аккаунт с телефона или другого компьютера</a></p>
   {ownedCoursesError?<p role="alert">Не удалось загрузить ваши курсы: {ownedCoursesError}. Проверьте авторизацию на этом устройстве. Курсы другого аккаунта не отображаются автоматически.</p>:null}
   {ownedCoursesLoaded&&!ownedCoursesError&&mine.length===0?<p role="status">В текущей сессии нет авторских курсов. Если курсы есть на другом устройстве, возможно, там используется другая учётная запись. Не создавайте их повторно до проверки доступа к исходному аккаунту.</p>:null}
   <div className="how-grid">
    {mine.map(c=><article className="panel" key={c.id}>
     <h3>{c.title}</h3><p>Версия {c.version_no} · {c.state}</p>
     <button disabled={busy} onClick={()=>void act(
      ()=>Promise.resolve(c),
      async()=>{setEditorStep("structure");await loadOutline(c)})}>Открыть редактор</button>
     <button type="button" disabled={busy} onClick={()=>void openAuthorPreview(c)}>{c.state==="PUBLISHED"?"Посмотреть курс":"Предпросмотр"}</button>
     <button disabled={busy||!authorOwner.current||c.state!=="PUBLISHED"||Boolean(versionPending)} onClick={()=>void newAuthorVersion(c)}>Новая версия</button>
     {versionPending?.course===c.id&&<button type="button" disabled={busy} onClick={()=>void newAuthorVersion(c,true)}>Проверить новую версию</button>}
    </article>)}
   </div>
   {(authorPrevious.length>0||authorNext)&&<nav aria-label="Страницы авторских курсов">
    <button disabled={busy||!authorPrevious.length} onClick={()=>void act(()=>loadAuthorCoursePage(authorPrevious.at(-1)??"",authorPrevious.slice(0,-1)),()=>{})}>← Предыдущие курсы</button>
    <button disabled={busy||!authorNext} onClick={()=>void act(()=>loadAuthorCoursePage(authorNext,[...authorPrevious,authorAfter.current]),()=>{})}>Следующие курсы →</button>
   </nav>}
  </section>}
  {view==="courses"&&course&&<section className="how-section academy-course-editor">
   <button type="button" className="academy-return" onClick={()=>navigate("courses")}>← Все курсы</button>
   <p className="academy-overline">Версия {course.version_no} · {course.state==="DRAFT"?"Черновик":"Опубликован"}</p>
   <h1>{course.title}</h1>
   <div className="academy-action-buttons"><button type="button" className="academy-blue-button" disabled={busy||Boolean(curriculumPending)} onClick={()=>void openAuthorPreview(course)}>{course.state==="PUBLISHED"?"Посмотреть курс":"Предпросмотр"}</button>{editorStep==="preview"&&<button type="button" onClick={()=>setEditorStep("structure")}>Вернуться к редактированию</button>}</div>
   {authorOwner.current&&<AcademyAuthorPrerequisitesEditor key={course.version_id+":"+course.state+":"+authorOwner.current} scope={{owner:authorOwner.current,course:course.id,version:course.version_id}} onSessionLost={invalidateIdentityViews}/>}
   <nav className="academy-steps" aria-label="Редактирование курса">
    <button type="button" aria-current={editorStep==="structure"?"step":undefined} disabled={Boolean(curriculumPending)} onClick={()=>setEditorStep("structure")}>1. Уроки</button>
    <button type="button" aria-current={editorStep==="media"?"step":undefined} disabled={!modules.length||course.state!=="DRAFT"||Boolean(curriculumPending)} onClick={()=>setEditorStep("media")}>2. Видео</button>
    <button type="button" aria-current={editorStep==="publish"?"step":undefined} disabled={!lessons.length||Boolean(curriculumPending)} onClick={()=>setEditorStep("publish")}>3. Публикация</button>
   </nav>
   {editorStep==="preview"&&<section className="academy-structure" aria-label="Предпросмотр курса">
    <section className="panel academy-outline-tree">
     <h2>Содержание курса</h2>
     <p>Режим автора · версия {course.version_no}. Покупки, зачисления и прогресс не создаются.</p>
     {modules.length===0&&<p>В курсе пока нет модулей.</p>}
     {[...modules].sort((a,b)=>a.ordinal-b.ordinal).map(m=><div key={m.id}>
      <h3>{m.title}</h3>
      {lessons.filter(l=>l.module_id===m.id).sort((a,b)=>a.ordinal-b.ordinal).map(l=>
       <button key={l.id} type="button" className="academy-module-heading" aria-current={previewLessonID===l.id?"true":undefined} onClick={()=>setPreviewLessonID(l.id)}>{l.ordinal}. {l.title}</button>)}
     </div>)}
    </section>
    <section className="panel academy-outline-action">
     {course.description&&<p>{course.description}</p>}
     {(()=>{const ordered=[...modules].sort((a,b)=>a.ordinal-b.ordinal).flatMap(m=>lessons.filter(l=>l.module_id===m.id).sort((a,b)=>a.ordinal-b.ordinal));
      const index=Math.max(0,ordered.findIndex(l=>l.id===previewLessonID));
      const lesson=ordered[index];
      if(!lesson)return <p>Добавьте уроки, чтобы проверить курс.</p>;
      return <article key={lesson.id}>
       <p>Урок {index+1} из {ordered.length}</p><h2>{lesson.title}</h2>
       {lesson.kind==="READING"&&<p style={{whiteSpace:"pre-wrap"}}>{lesson.body}</p>}
       {lesson.kind==="VIDEO"&&<AcademyLessonVideos key={course.version_id+":"+lesson.id} authorVersionId={course.version_id} lessonId={lesson.id} available={true}/>}
       {lesson.kind==="ASSESSMENT"&&<div><p>Задание · проходной балл: {lesson.passing_score}</p>{lesson.body&&<p style={{whiteSpace:"pre-wrap"}}>{lesson.body}</p>}<label>Ответ ученика (предпросмотр)<textarea disabled placeholder="В режиме автора ответы не отправляются"/></label></div>}
       <div className="academy-action-buttons"><button type="button" disabled={index===0} onClick={()=>setPreviewLessonID(ordered[index-1].id)}>← Предыдущий урок</button><button type="button" disabled={index===ordered.length-1} onClick={()=>setPreviewLessonID(ordered[index+1].id)}>Следующий урок →</button></div>
      </article>
     })()}
    </section>
   </section>}
   {editorStep==="structure"&&<div className="academy-structure">
    <section className="panel academy-outline-tree" aria-label="Дерево курса">
     <div className="academy-tree-heading">
      <div><p className="academy-overline">Содержание</p><h2>Модули и уроки</h2></div>
      <button type="button" disabled={busy||course.state!=="DRAFT"||Boolean(curriculumPending)}
       onClick={()=>setStructureAction("module")}>＋ Модуль</button>
     </div>
     {modules.length===0?<div className="academy-empty-outline">
      <strong>Пока нет модулей</strong>
      <p>Начните с раздела курса. Например: «Основы», затем добавьте в него уроки.</p>
      <button type="button" disabled={busy||course.state!=="DRAFT"||Boolean(curriculumPending)} onClick={()=>setStructureAction("module")}>Создать первый модуль</button>
     </div>:<div className="academy-module-list">
      {[...modules].sort((a,b)=>a.ordinal-b.ordinal).map(m=><article key={m.id} className={moduleID===m.id?"academy-module-selected":""}>
       <button type="button" className="academy-module-heading" aria-current={moduleID===m.id?"true":undefined}
        disabled={Boolean(curriculumPending)} onClick={()=>{setModuleID(m.id);setStructureAction("overview")}}>
        <span className="academy-module-number">{m.ordinal}</span><strong>{m.title}</strong>
        <small>{lessons.filter(l=>l.module_id===m.id).length} ур.</small>
       </button>
       {lessons.filter(l=>l.module_id===m.id).sort((a,b)=>a.ordinal-b.ordinal).map((l,i)=>
        <div className="academy-lesson-line" key={l.id}>
         <span className="academy-lesson-icon" aria-hidden="true">{l.kind==="VIDEO"?"▶":l.kind==="READING"?"▤":"✓"}</span>
         <span className="academy-lesson-name">{i+1}. {l.title}<small>{l.kind==="VIDEO"?"Видеоурок":l.kind==="READING"?"Текст":"Задание"}</small></span>
         {l.kind==="VIDEO"&&<button type="button" className="academy-lesson-video"
          disabled={busy||Boolean(curriculumPending)} onClick={()=>{if(course.state==="DRAFT"){setFocusedVideoLessonID(l.id);setEditorStep("media")}else void openAuthorPreview(course,l.id)}}>
          Видео →</button>}
        </div>)}
       {course.state==="DRAFT"&&<button type="button" className="academy-add-lesson"
        disabled={Boolean(curriculumPending)} onClick={()=>{setModuleID(m.id);setStructureAction("lesson")}}>＋ Добавить урок</button>}
      </article>)}
     </div>}
    </section>
    <section className="panel academy-outline-action" aria-label="Действия с курсом">
     {structureAction==="overview"&&<>
      <p className="academy-overline">Следующее действие</p>
      <h2>{modules.length===0?"Создайте первый модуль":lessons.length===0?"Добавьте первый урок":"Редактирование курса"}</h2>
      <p>{modules.length===0?"Модуль — это раздел курса, объединяющий несколько уроков.":
       lessons.length===0?"Выберите модуль слева и создайте в нём первый урок.":
       "Выберите модуль или урок слева. Видео прикрепляется к конкретному видеоуроку."}</p>
      <div className="academy-action-summary">
       <span><strong>{modules.length}</strong> модулей</span><span><strong>{lessons.length}</strong> уроков</span>
       <span><strong>{lessons.filter(l=>l.kind==="VIDEO").length}</strong> видеоуроков</span>
      </div>
      <button type="button" className="academy-blue-button" disabled={busy||course.state!=="DRAFT"||Boolean(curriculumPending)}
       onClick={()=>setStructureAction(modules.length?"lesson":"module")}>
       {modules.length?"＋ Добавить урок":"＋ Создать модуль"}</button>
      {modules.length>0&&<button type="button" className="academy-secondary-action" onClick={()=>setStructureAction("module")} disabled={busy||course.state!=="DRAFT"||Boolean(curriculumPending)}>Добавить ещё модуль</button>}
     </>}
     {structureAction==="module"&&<form className="academy-compact-form" onSubmit={addModule}>
      <p className="academy-overline">Новый раздел</p><h2>Добавить модуль</h2>
      <p>Например: «Теория», «Практика», «Итоговые задания».</p>
      <label htmlFor="academy-module">Название модуля</label>
      <input id="academy-module" disabled={Boolean(curriculumPending)} value={moduleTitle} onChange={e=>setModuleTitle(e.target.value)} required maxLength={200} autoFocus placeholder="Например: Основы"/>
      <div className="academy-action-buttons"><button type="submit" className="academy-blue-button" disabled={busy||Boolean(curriculumPending)||course.state!=="DRAFT"||!moduleTitle.trim()}>Сохранить модуль</button>
       <button type="button" disabled={Boolean(curriculumPending)} onClick={()=>setStructureAction("overview")}>Отмена</button></div>
     </form>}
     {structureAction==="lesson"&&<form className="academy-compact-form" onSubmit={addLesson}>
      <p className="academy-overline">Новый материал</p><h2>Добавить урок</h2>
      <label htmlFor="academy-module-select">В какой модуль?</label>
      <select id="academy-module-select" disabled={Boolean(curriculumPending)} value={moduleID} onChange={e=>setModuleID(e.target.value)} required>
       {modules.map(m=><option key={m.id} value={m.id}>{m.ordinal}. {m.title}</option>)}
      </select>
      <label htmlFor="academy-lesson-title">Название урока</label>
      <input id="academy-lesson-title" disabled={Boolean(curriculumPending)} value={lessonTitle} onChange={e=>setLessonTitle(e.target.value)} required maxLength={200} autoFocus placeholder="Например: Введение"/>
      <label htmlFor="academy-lesson-kind">Формат урока</label>
      <select id="academy-lesson-kind" disabled={Boolean(curriculumPending)} value={lessonKind} onChange={e=>setLessonKind(e.target.value as Lesson["kind"])}>
       <option value="VIDEO">Видео</option><option value="READING">Текст</option><option value="ASSESSMENT">Проверочное задание</option>
      </select>
      {lessonKind!=="VIDEO"&&<><label htmlFor="academy-lesson-body">Содержание урока</label>
       <textarea id="academy-lesson-body" disabled={Boolean(curriculumPending)} value={lessonBody} onChange={e=>setLessonBody(e.target.value)}/></>}
      {lessonKind==="ASSESSMENT"&&<><label htmlFor="academy-pass">Проходной балл</label>
       <input id="academy-pass" disabled={Boolean(curriculumPending)} type="number" min={1} max={100} value={passingScore} onChange={e=>setPassingScore(Number(e.target.value))}/></>}
      {lessonKind==="VIDEO"&&<p className="academy-form-tip">После создания сразу откроется загрузка видео именно в этот урок.</p>}
      <div className="academy-action-buttons"><button type="submit" className="academy-blue-button" disabled={busy||Boolean(curriculumPending)||!moduleID||course.state!=="DRAFT"||!lessonTitle.trim()}>Сохранить урок</button>
       <button type="button" disabled={Boolean(curriculumPending)} onClick={()=>setStructureAction("overview")}>Отмена</button></div>
     </form>}
     {curriculumPending&&<div role="status"><p>{curriculumPending.confirmedItemID?"Сохранение подтверждено, проверяется программа: ":"Проверяется сохранение материала: "}{curriculumPending.input.title}</p><button type="button" disabled={busy} onClick={()=>void commitCurriculum(curriculumPending.module,curriculumPending.input,true)}>{curriculumPending.confirmedItemID?"Обновить программу без повторной записи":"Проверить сохранение материала"}</button>{!curriculumPending.confirmedItemID&&<button type="button" disabled={busy} onClick={()=>void commitCurriculum(curriculumPending.module,curriculumPending.input,false,true)}>Повторить тот же запрос материала</button>}</div>}
    </section>
    <div className="academy-extra-settings">
     <h2>Дополнительные настройки</h2>
     <p>Здесь можно настроить даты открытия уроков и правила пересдач. Права на материалы подтверждаются на шаге «Публикация».</p>
     {course.state==="DRAFT"&&<details className="academy-advanced-details" aria-label="Расписание и лимиты уроков" onToggle={e=>setLessonPolicyOpen(e.currentTarget.open)}><summary>Расписание и ограничения уроков</summary><section>
      <h4>Расписание уроков и пересдачи</h4>
      {lessons.map(lesson=><div key={lesson.id}>
       <h5>{lesson.title}</h5>
       {authorOwner.current?<AcademyAuthorLessonPolicyEditor key={course.version_id+":"+lesson.id} scope={{owner:authorOwner.current,course:course.id,version:course.version_id,lesson:lesson.id,kind:lesson.kind}} enabled={lessonPolicyOpen} onSessionLost={invalidateIdentityViews} onNotice={setNotice}/>:<p>Сессия автора ещё не подтверждена.</p>}
      </div>)}
     </section></details>}
    </div>
   </div>}
   {editorStep==="structure"&&<div className="academy-next"><button type="button" className="academy-blue-button" disabled={!modules.length||course.state!=="DRAFT"||Boolean(curriculumPending)} onClick={()=>setEditorStep("media")}>Далее: видео →</button></div>}
   {editorStep==="media"&&course.state==="DRAFT"&&<CloudMediaEditor key={`${course.id}:${course.version_id}`} courseId={course.id} versionId={course.version_id} modules={mediaModuleOptions} focusedLessonId={focusedVideoLessonID} lessons={mediaLessonOptions}/>}
   {editorStep==="media"&&<div className="academy-next"><button type="button" onClick={()=>setEditorStep("structure")}>← К урокам</button><button type="button" className="academy-blue-button" onClick={()=>setEditorStep("publish")}>Далее: публикация →</button></div>}
   {editorStep==="publish"&&<section className="panel academy-publish-overview"><h2>1. Проверьте содержание курса</h2><p>Модулей: {modules.length} · уроков: {lessons.length} · видеоуроков: {lessons.filter(l=>l.kind==="VIDEO").length}</p><p>Перед публикацией проверьте содержание и прикреплённые видео. После публикации эта версия станет неизменяемой.</p><div className="academy-publish-review-actions"><button type="button" onClick={()=>setEditorStep("structure")}>Проверить уроки</button><button type="button" onClick={()=>{if(course.state==="DRAFT")setEditorStep("media");else void openAuthorPreview(course,lessons.find(l=>l.kind==="VIDEO")?.id)}}>Проверить видео</button><button type="button" onClick={()=>void openAuthorPreview(course)}>Открыть предпросмотр</button></div></section>}
   {editorStep==="publish"&&course.state==="DRAFT"&&<section className="panel academy-publish-rights" aria-label="Декларация авторских прав">
      <h2>2. Подтвердите авторские права</h2>
      <p>Один раз укажите, откуда материалы курса, и подтвердите своё право их публиковать.</p>
      <label htmlFor="academy-original-rights">Источник материалов</label>
      <input id="academy-original-rights" ref={rightsInputRef} value={rightsSource}
       aria-describedby="academy-original-rights-hint" disabled={busy}
       placeholder="Например: мои авторские лекции и видеозаписи"
       onChange={e=>{setRightsSource(e.target.value);setRightsRecorded(false);setRightsFeedback("");setPublishError("")}}/>
      <p id="academy-original-rights-hint">Назовите источник материалов как удобно, например «№1» или «мои лекции». Галочка сама по себе не сохраняет подтверждение.</p>
      <label className="academy-rights-checkbox"><input type="checkbox" checked={rightsAgreed} disabled={busy}
       onChange={e=>{setRightsAgreed(e.target.checked);setRightsFeedback("");setPublishError("")}}/>
       Подтверждаю авторство и право публикации</label>
      <button type="button" className="academy-blue-button" disabled={busy||publicationPending!==null}
       onClick={async()=>{
        setRightsFeedback("");setPublishError("");
        if(!rightsSource.trim()){
         setRightsFeedback("Укажите источник материалов. Можно назвать его даже «№1». ");
         rightsInputRef.current?.focus();
         return;
        }
        if(!rightsAgreed){
         setRightsFeedback("Поставьте отметку о праве публикации.");
         return;
        }
        if(lessons.length===0){
         setRightsFeedback("Сначала добавьте хотя бы один урок.");
         return;
        }
        const owner=authorOwner.current;if(!owner){setRightsFeedback("Владелец авторских курсов не подтверждён.");return;}
        const scope={owner,course:course.id,version:course.version_id},epoch=projectionEpoch.current,identity=identityEpoch.current,source=rightsSource.trim();
        const current=()=>epoch===projectionEpoch.current&&identity===identityEpoch.current&&authorOwner.current===owner&&projection.current?.kind==="author"&&projection.current.id===scope.course&&projection.current.version===scope.version;
        if(!current()||publicationLock.current||busy)return;
        publicationLock.current=true;setBusy(true);
        try{
         const checked=await confirmAcademyOriginalRights((path,body,headers)=>api<unknown>(path,body,headers,AbortSignal.timeout(15000),"error"),scope,source,current);
         if(!checked||!current())return;
         if(!checked.confirmed||!checked.provenance_ref)throw Error("Подтверждение не найдено в сохранённых данных этой версии. Проверьте уроки и повторите.");
         setRightsSource(checked.provenance_ref);setRightsRecorded(true);
         setRightsFeedback(checked.provenance_ref===source
          ?"Права подтверждены. Теперь можно опубликовать курс."
          :"Права уже подтверждены для этой версии. Используется ранее сохранённый источник: «"+checked.provenance_ref+"».");
        }catch(error){
         if(!current())return;
         if([401,403].includes((error as {status?:number})?.status??0)){invalidateIdentityViews();return;}
         setRightsRecorded(false);
         setRightsFeedback(error instanceof Error?error.message:"Не удалось сохранить подтверждение.");
        }finally{publicationLock.current=false;setBusy(false)}
       }}>Подтвердить права</button>
      {rightsFeedback&&<p className={rightsRecorded?"academy-inline-result":"academy-inline-error"} role="status">{rightsFeedback}</p>}
     </section>}
   {editorStep==="publish"&&course.state==="DRAFT"&&<div className="academy-publish-submit">
    <button type="button" className="academy-blue-button" disabled={busy||lessons.length===0}
     onClick={()=>void publishCurriculum(publicationPending!==null)}>{publicationPending?"Проверить публикацию без повторной записи":"Опубликовать курс"}</button>
    {publishError&&<p className="academy-publish-error" role="alert">{publishError}</p>}
   </div>}
  </section>}
  {view==="courses"&&course&&<section className="academy-course-offer" aria-label="Доступ и стоимость курса">
   <div className="panel academy-offer-panel">
    <h2>Доступ к курсу</h2>
    <p className="academy-offer-current">Условия: <strong>{course.access_mode==="FREE"?"Бесплатно":course.access_mode==="PAID"?"Платный · "+((course.price_minor||0)/100).toLocaleString("ru-RU")+" ₽":"Доступ не открыт"}</strong>{course.state!=="PUBLISHED"&&<span> · курс пока черновик</span>}</p>
    <form onSubmit={async e=>{
     e.preventDefault();
     const rub=Number(offerPriceRub);
     if(offerMode==="PAID"&&(!Number.isSafeInteger(rub)||rub<1||rub>100000000)){
      setOfferFeedback({kind:"error",message:"Укажите цену целым числом от 1 до 100 000 000 ₽."});return;
     }
     const selected=course,epoch=projectionEpoch.current,identity=identityEpoch.current;
     const current=()=>epoch===projectionEpoch.current&&identity===identityEpoch.current&&projection.current?.id===selected.id;
     setOfferFeedback(null);setBusy(true);
     try{
      const saved=await api<CourseOffer>(`/v1/academy/courses/${selected.id}/offer`,{
       access_mode:offerMode,price_minor:offerMode==="FREE"?0:rub*100
      });
      if(!current())return;
      const confirmed=await readAuthorCourse(selected.id);
      if(!current())return;
      if(!confirmed||confirmed.access_mode!==saved.access_mode||confirmed.price_minor!==saved.price_minor){
       throw new Error("Сохранение не подтверждено сервером. Перезагрузите список курсов.");
      }
      setCourse(old=>old?.id===selected.id?{...old,access_mode:confirmed.access_mode,price_minor:confirmed.price_minor,currency:confirmed.currency}:old);
      setMine(old=>old.map(item=>item.id===confirmed.id?confirmed:item));
      // Saving a price is not commercial publication. Only the public
      // catalog owner can project the newly available course.
      if(current())await loadCatalog({},[]);
      if(!current())return;
      setOfferFeedback({kind:"success",message:saved.access_mode==="FREE"?
       (course.state==="PUBLISHED"?"Сохранено: курс доступен бесплатно.":"Сохранено: бесплатный доступ после публикации курса."):"Сохранено: "+(saved.price_minor/100).toLocaleString("ru-RU")+" ₽. Для платного курса проверьте коммерческую публикацию."});
     }catch(error){
      if(current()){if(academyAuthorityRejected(error))invalidateIdentityViews();else setOfferFeedback({kind:"error",message:error instanceof Error?error.message:"Не удалось сохранить условия доступа."});}
     }finally{setBusy(false)}
    }}>
     <fieldset className="academy-offer-choice"><legend>Как открыть курс?</legend>
      <label><input type="radio" name="academy-access-mode" checked={offerMode==="FREE"}
       onChange={()=>{setOfferMode("FREE");setOfferFeedback(null)}}/> <span>Открытый <small>Бесплатно для учеников</small></span></label>
      <label><input type="radio" name="academy-access-mode" checked={offerMode==="PAID"}
       onChange={()=>{setOfferMode("PAID");setOfferFeedback(null)}}/> <span>Платный <small>Доступ после оплаты</small></span></label>
     </fieldset>
     {offerMode==="PAID"&&<label className="academy-offer-price">Стоимость курса, ₽
      <input type="number" min={1} max={100000000} step={1} required value={offerPriceRub}
       onChange={e=>{setOfferPriceRub(e.target.value);setOfferFeedback(null)}} aria-label="Цена курса в рублях"/>
     </label>}
     <button type="submit" className="academy-blue-button" disabled={busy}>
      {busy?"Сохраняем…":"Сохранить"}
     </button>
     {offerFeedback&&<p className={offerFeedback.kind==="success"?"academy-inline-result":"academy-inline-error"} role="status" aria-label="Результат сохранения цены">{offerFeedback.message}</p>}
    </form>
    {course.access_mode==="PAID"&&<section aria-label="Коммерческая публикация курса" className="academy-publication-status">
     <h3>Коммерческая публикация</h3>
     <p>Публикация программы и сохранение цены сами по себе не открывают платную продажу.</p>
     {commercialPublication?<p role="status">{commercialPublicationLabel(commercialPublication)}</p>:<p role="status">Коммерческое состояние пока не подтверждено.</p>}
     {commercialError&&<p role="alert">{commercialError}</p>}
     <button type="button" disabled={busy||commercialBusy} onClick={()=>void readCommercialPublication(course)}>Проверить состояние продажи</button>
     {commercialPublication?.can_publish&&<div>
      <p>Подтверждённая цена продажи: {(commercialPublication.price_minor/100).toLocaleString("ru-RU")} ₽.</p>
      {offerMode!=="PAID"||Number(offerPriceRub)*100!==commercialPublication.price_minor?<p>Сначала сохраните изменённые условия продажи.</p>:null}
      <button type="button" className="academy-blue-button" disabled={busy||commercialBusy||offerMode!=="PAID"||Number(offerPriceRub)*100!==commercialPublication.price_minor||course.price_minor!==commercialPublication.price_minor} onClick={()=>void publishCommercialOffer()}>Опубликовать платное предложение</button>
     </div>}
    </section>}
    {offerMode==="PAID"&&<p className="academy-offer-note">Оплату выполняет внешний банк. Подключение и состояние банка проверяются отдельно при оплате.</p>}
   </div>
  </section>}
  {view==="courses"&&course&&course.state==="PUBLISHED"&&<section className="how-section">
   <h2>Учебные потоки преподавателя</h2>
   <form className="panel specialist-form" onSubmit={e=>{e.preventDefault();void submitAuthorCohort();}}>
    <label htmlFor="r8-cohort-title">Название потока</label>
    <input id="r8-cohort-title" value={cohortTitle} disabled={busy||authorCohortPending!==null} onChange={e=>setCohortTitle(e.target.value)} required/>
    <label htmlFor="r8-cohort-capacity">Количество мест</label>
    <input id="r8-cohort-capacity" type="number" min={1} max={100000} value={cohortCapacity} disabled={busy||authorCohortPending!==null}
     onChange={e=>setCohortCapacity(Number(e.target.value))} required/>
    <label htmlFor="r8-cohort-start">Начало занятий</label>
    <input id="r8-cohort-start" type="datetime-local" value={cohortStarts} disabled={busy||authorCohortPending!==null}
     onChange={e=>setCohortStarts(e.target.value)} required/>
    <label htmlFor="r8-cohort-close">Конец записи (необязательно)</label>
    <input id="r8-cohort-close" type="datetime-local" value={cohortCloses} disabled={busy||authorCohortPending!==null}
     onChange={e=>setCohortCloses(e.target.value)}/>
    <button disabled={busy||!cohortStarts||!authorOwner.current||authorCohortPending!==null}>Создать поток</button>
    {authorCohortPending&&<div role="status"><p>Ожидает подтверждения: {authorCohortPending.input.label}</p><button type="button" disabled={busy} onClick={()=>void submitAuthorCohort(true)}>Проверить создание потока</button><button type="button" disabled={busy} onClick={()=>void submitAuthorCohort(false,true)}>Повторить тот же запрос</button></div>}
   </form>
   {authorCohorts.filter(h=>h.version_id===course.version_id).map(h=><p key={h.id}>{h.label}: {h.members} из {h.capacity} мест</p>)}
  </section>}
  {view==="learning"&&activeEnrollment&&<section className="how-section">
   <h2>Прохождение курса</h2>
   <p role="status">Выполнено уроков: {enrollmentProgress?.completed??lessons.filter(lesson=>lesson.completed===true).length} из {enrollmentProgress?.total??lessons.length}.</p>
   {enrollmentProgress&&<p role="status">{academyProgressLabel(enrollmentProgress)} {enrollmentProgress.next_lesson_id&&<a href={"#academy-lesson-"+enrollmentProgress.next_lesson_id}>Перейти к уроку</a>}</p>}
   {enrollmentProgress&&enrollmentProgress.completed!==lessons.filter(lesson=>lesson.completed===true).length&&<button type="button" disabled={busy} onClick={()=>void act(()=>loadLearning(activeEnrollment),()=>{})}>Обновить уроки после изменения прогресса</button>}
   {attemptHistoryError&&<p role="alert">История выполненных заданий временно недоступна. Уроки можно изучать; повторите открытие курса, чтобы загрузить историю.</p>}
   <h3>Доступные учебные потоки</h3>
   {cohortError?<p role="alert">Список потоков временно недоступен; обучение продолжается.</p>:cohorts.length===0?<p>Потоки для этой версии курса ещё не объявлены.</p>:cohorts.map(h=><article className="panel" key={h.id}>
    <strong>{h.label}</strong><p>Мест: {h.members} из {h.capacity}; начало: {h.starts_at?new Date(h.starts_at).toLocaleString("ru-RU"):"не задано"}</p>
    {academyCohortPrerequisiteLabels(h).length>0&&<div role="status"><p>Для записи в поток завершите предварительные курсы:</p><ul>{academyCohortPrerequisiteLabels(h).map((label,i)=><li key={h.unmet_prerequisites![i].version_id}>{label}</li>)}</ul></div>}
    <button disabled={busy||h.is_member||!cohortPending.includes(h.id)&&!academyCohortCanJoin(h)} onClick={()=>void joinExactCohort(activeEnrollment,h.id)}>{h.is_member?"Вы уже записаны":cohortPending.includes(h.id)?"Проверить запись в поток":"Записаться в поток"}</button>
   </article>)}
   {cohortPrevious.length>0&&<button disabled={busy} onClick={()=>void changeCohortPage(activeEnrollment,cohortPrevious.at(-1)??"",cohortPrevious.slice(0,-1))}>Предыдущие потоки</button>}
   {cohortNext&&<button disabled={busy} onClick={()=>void changeCohortPage(activeEnrollment,cohortNext,[...cohortPrevious,cohortCursor.current])}>Следующие потоки</button>}

   <p>Материал доступен только владельцу активного права обучения.</p>
   <div className="how-grid">
    {lessons.map(l=><article className="panel" key={l.id} id={"academy-lesson-"+l.id}>
     <h3>{l.title}</h3><p>{l.kind} {l.completed?"· выполнено":""}</p>
     {l.available===false&&<p role="status">Урок ещё не открыт или срок его изучения истёк.</p>}
     {l.available!==false&&l.kind==="READING"&&<p style={{whiteSpace:"pre-wrap"}}>{l.body}</p>}
     {l.kind==="VIDEO"&&<AcademyLessonVideos enrollmentId={activeEnrollment.id} lessonId={l.id} available={l.available!==false}/>}
     {l.kind==="VIDEO"&&l.available!==false&&!l.completed&&<div>
      <p>После полного получения всех видео этого урока подтвердите изучение. Перемотка сама по себе не засчитывает недоставленные фрагменты.</p>
      <button disabled={busy||!enrollmentOwner.current} onClick={()=>void completeLesson(activeEnrollment,l)}>
       Подтвердить изучение видео
      </button>
     </div>}
     {l.kind==="ASSESSMENT"&&(l.available!==false||enrollmentOwner.current)&&<section aria-label={`Результаты: ${l.title}`}>
      {enrollmentOwner.current&&<button type="button" disabled={busy} onClick={()=>void refreshAssessment(activeEnrollment,l.id)}>Проверить историю задания</button>}
      {enrollmentOwner.current&&!exactAssessment(activeEnrollment,l.id)&&<p>Перед отправкой проверьте точную историю задания.</p>}
      {(!enrollmentOwner.current||exactAssessment(activeEnrollment,l.id))&&<>
      {(exactAssessment(activeEnrollment,l.id)?.attempts??learnerAttempts).filter(a=>a.lesson_id===l.id).map(a=>
       <p key={a.id}>Попытка {a.attempt_no}: {a.result==="PENDING"?"Ожидает проверки":a.result==="PASSED"?"Зачтено":"Не зачтено"}
        {a.score!==undefined?` · ${a.score}/100`:""}</p>)}
      {(exactAssessment(activeEnrollment,l.id)?.attempts??learnerAttempts).filter(a=>a.lesson_id===l.id&&(a.result==="FAILED"||a.result==="PASSED")).map(a=>
       <div key={`appeal-${a.id}`}>
        {(exactAssessment(activeEnrollment,l.id)?.appeals??learnerAppeals).some(x=>x.attempt_id===a.id)?
         <p>Апелляция: {academyAppealStateLabel((exactAssessment(activeEnrollment,l.id)?.appeals??learnerAppeals).find(x=>x.attempt_id===a.id)?.state)}</p>:(!enrollmentOwner.current&&appealError)?
         <p role="alert">История апелляций временно недоступна. Повторная подача заблокирована до проверки.</p>:
         <form onSubmit={event=>{event.preventDefault();const form=new FormData(event.currentTarget);
          if(enrollmentOwner.current){void submitExactAppeal(activeEnrollment,l.id,a.id,String(form.get("reason")||""));return;}
          void act(()=>api<LearnerAppeal>(`/v1/academy/attempts/${a.id}/appeals`,{
           reason:String(form.get("reason")||"")
          }),async()=>{if(await loadLearning(activeEnrollment))setNotice("Апелляция подана.")})}}>
          <label>Причина апелляции <textarea name="reason" minLength={10} maxLength={2000} required/></label>
          <button disabled={busy}>Оспорить оценку</button>
         </form>}
       </div>)}
      {assessmentPending[l.id]?.enrollment===activeEnrollment.id?<>{assessmentConflicts[l.id]?<button disabled={busy} onClick={()=>void resolveAssessmentConflict(activeEnrollment,l.id)}>Проверить конфликт попытки</button>:<button disabled={busy} onClick={()=>void submitExactAssessment(activeEnrollment,l.id)}>Повторить подтверждение той же попытки</button>}</>:
       (exactAssessment(activeEnrollment,l.id)?.attempts??learnerAttempts).some(a=>a.lesson_id===l.id&&(a.result==="PENDING"||a.result==="PASSED"))||Boolean(exactAssessment(activeEnrollment,l.id)&&!exactAssessment(activeEnrollment,l.id)?.can_submit)
       ?<p>Новая попытка сейчас недоступна: проверьте срок, лимит попыток и результат проверки.</p>
       :<form onSubmit={e=>{e.preventDefault();if(enrollmentOwner.current){void submitExactAssessment(activeEnrollment,l.id);return;}void act(
        ()=>api<{id:string}>(`/v1/academy/enrollments/${activeEnrollment.id}/assessments/${l.id}/attempts`,
        {response:attemptResponse[l.id]||""}),async a=>{
         setAttemptResponse(previous=>({...previous,[l.id]:""}));
         if(!await loadLearning(activeEnrollment))return;
         setNotice(`Работа отправлена на проверку. ID: ${a.id}`);
        })}}>
        <label htmlFor={`attempt-${l.id}`}>Ответ</label>
        <textarea id={`attempt-${l.id}`} value={attemptResponse[l.id]||""}
         onChange={e=>setAttemptResponse(previous=>({...previous,[l.id]:e.target.value}))} required/>
        <button disabled={busy||activeEnrollment.state!=="ACTIVE"||l.available===false}>Отправить на проверку</button>
       </form>}
      </>}
     </section>}
     {l.available!==false&&l.kind==="READING"&&<button disabled={busy||l.completed||!enrollmentOwner.current} onClick={()=>void completeLesson(activeEnrollment,l)}>Отметить выполнение</button>}
    </article>)}
   </div>
   {activeEnrollment.state==="COMPLETED"?<button disabled={busy} onClick={()=>void finishCourse(activeEnrollment,true)}>Проверить сертификат</button>:
    <button disabled={busy||lessons.length===0||!lessons.every(lesson=>lesson.completed===true)} onClick={()=>void finishCourse(activeEnrollment)}>Завершить курс и получить сертификат</button>}
   {certificate&&<p>Сертификат подтверждён. <button type="button" disabled={busy} onClick={()=>void act(()=>openCertificate(certificate),()=>{})}>Проверить сертификат обучения</button>. Профессиональная квалификация не присваивается.</p>}
  </section>}
  {view==="reports"&&!authorReport&&<p role="status" className="panel">{reportBusy?"Загружаем результаты…":"Отчёт пока недоступен. Обновите страницу или попробуйте позже."}</p>}
  {view==="reports"&&authorReport&&<section className="how-section" aria-label="Результаты обучения и подтверждённые оплаты">
   <h2>Результаты моих курсов</h2>
   {authorReport.totals?<p>Всего курсов: {authorReport.totals.course_count} · Зачислений всего: {authorReport.totals.enrollments} · Завершений всего: {authorReport.totals.completed}</p>:<p>Показана только доступная страница. Общие результаты не подтверждены.</p>}
   <div className="how-grid">{authorReport.courses.map(item=><article className="panel" key={item.course_id}>
    <h3>{item.title}</h3>
    <p>Зачислено: {item.enrollments} · Завершили: {item.completed} · Действующий доступ: {item.active_access}</p>
    <p>Задания: ожидают проверки {item.pending_assessments}, зачтено {item.passed_assessments}</p>
    {authorReport.gross_captures.filter(e=>e.course_id===item.course_id).map(e=>
     <p key={e.currency}>Подтверждённых оплат: {e.captured_count}; валовая сумма: {e.captured_gross_minor} {e.currency} (в минимальных денежных единицах).</p>)}
   </article>)}</div>
   <div role="group" aria-label="Страницы результатов курсов">
    {reportPrevious.length>0&&<button type="button" disabled={reportBusy} onClick={()=>void navigateReportPage(reportPrevious.at(-1)??"",reportPrevious.slice(0,-1))}>Предыдущие результаты</button>}
    {authorReport.next_cursor&&<button type="button" disabled={reportBusy} onClick={()=>void navigateReportPage(authorReport.next_cursor!,[...reportPrevious,reportAfter.current])}>Следующие результаты</button>}
   </div>
   <p>Валовая сумма подтверждённых списаний не является доходом автора. Возвраты, комиссии, доли правообладателей и выплаты рассчитывает только канонический финансовый контур. До его сверки чистый доход не показывается.</p>
  </section>}
  {view==="reports"&&<AcademySellerBankHistoryView onSessionLost={invalidateIdentityViews}/>}
  {view==="reviews"&&<AcademyAppealReview key={appealReviewGeneration}/>}
  {view==="reviews"&&<AcademyEducationalOutcomes key={`grades:${appealReviewGeneration}`} kind="GRADE"/>}
  {view==="reviews"&&<AcademyEducationalOutcomes key={`appeals:${appealReviewGeneration}`} kind="APPEAL"/>}
  {view==="reviews"&&<section id="academy-reviews" className="how-section"><h2>Проверка заданий преподавателем</h2>
   {reviewError&&<p role="alert">Очередь проверки работ недоступна: {reviewError}. Проверка новых оценок заблокирована до подтверждения прав.</p>}
   <div className="how-grid">{pendingReviews.map(item=><article className="panel" key={item.attempt_id}>
    <h3>{item.course_title} — {item.lesson_title}</h3>
    <p>Попытка {item.attempt_no}, рубрика {item.rubric_version}, порог {item.passing_score}/100</p>
    <p style={{whiteSpace:"pre-wrap"}}>{item.response_text}</p>
    <button disabled={busy||reviewPending!==null||!reviewOwner.current} onClick={()=>{setAttemptID(item.attempt_id);setEvaluationScore(item.passing_score);setEvaluationEvidence("")}}>Проверить эту работу</button>
   </article>)}</div>
   {pendingReviews.length===0&&!reviewError&&<p>На этой странице нет работ на проверку.</p>}
   <div role="group" aria-label="Страницы проверки работ">
    {reviewPrevious.length>0&&<button disabled={busy||reviewPending!==null} onClick={()=>navigateReviewPage(reviewPrevious.at(-1)??"",reviewPrevious.slice(0,-1))}>Предыдущие работы</button>}
    {reviewNext&&<button disabled={busy||reviewPending!==null} onClick={()=>navigateReviewPage(reviewNext,[...reviewPrevious,reviewAfter.current])}>Следующие работы</button>}
   </div>
   <form className="panel specialist-form" onSubmit={e=>{e.preventDefault();void submitReview()}}>
    <label htmlFor="academy-attempt">ID попытки ученика (из очереди)</label>
    <input id="academy-attempt" value={reviewPending?.attempt.attempt_id??attemptID} readOnly/>
    <label htmlFor="academy-score">Оценка от 0 до 100</label>
    <input id="academy-score" type="number" min={0} max={100} step={1} value={evaluationScore} disabled={busy||reviewPending!==null} onChange={e=>setEvaluationScore(Number(e.target.value))}/>
    <label htmlFor="academy-evidence">Ссылка на проверяемое доказательство решения (opaque reference)</label>
    <input id="academy-evidence" value={evaluationEvidence} disabled={busy||reviewPending!==null} onChange={e=>setEvaluationEvidence(e.target.value)} />
    <button disabled={busy||(!reviewPending&&(Boolean(reviewError)||!reviewOwner.current||!attemptID||!evaluationEvidence.trim()))}>{reviewPending?"Проверить то же решение":"Зафиксировать оценку"}</button>
    {reviewPending&&<button type="button" disabled={busy} onClick={()=>{setReviewPending(null);setAttemptID("");setEvaluationEvidence("");void refresh();}}>Вернуться к актуальной очереди</button>}
   </form>
  </section>}
  </div>
 </main>;
}
