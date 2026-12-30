"use client";

import {useCallback,useEffect,useRef,useState} from "react";
import {requireAcademyAuthorReport,type AcademyAuthorReport} from "../../../../packages/contracts/src/academy-author-report";

type Course={id:string;title:string;state:string;version_id?:string;version_no:number};
const courseStatus=(state:string)=>state==="PUBLISHED"?"Опубликован":state==="DRAFT"?"Черновик":state;
const academyCourseURL=(course:Course)=>course.version_id?`/academy?tab=courses&course_id=${encodeURIComponent(course.id)}&version_id=${encodeURIComponent(course.version_id)}`:"/academy?tab=courses";


async function getAcademy<T>(path:string,signal:AbortSignal):Promise<T>{
 const response=await fetch(path,{credentials:"same-origin",cache:"no-store",signal,headers:{"Accept":"application/json"}});
 if(!response.ok)throw new Error(response.status===401?"Войдите в свой аккаунт APGIC":"Не удалось загрузить данные обучения");
 return response.json() as Promise<T>;
}

// One specialist workspace entry-point, backed by the canonical Academy API.
// Course editing, grading, identity, entitlements and finance remain with their
// existing owners; this is a read-only navigation and status surface.
export function SpecialistAcademyWorkspace(){
 const [courses,setCourses]=useState<Course[]>([]);
 const [report,setReport]=useState<AcademyAuthorReport|null>(null);
 const [notice,setNotice]=useState("");
 const [busy,setBusy]=useState(false);
 // Account/session changes must never leave the previous specialist's course,
 // learner or gross-capture figures on screen. Only the newest read may commit.
 const activeRequest=useRef<AbortController|null>(null);
 const refresh=useCallback(async()=>{
  activeRequest.current?.abort();
  const request=new AbortController();
  activeRequest.current=request;
  setBusy(true);
  setCourses([]);
  setReport(null);
  setNotice("");
  try{
   const [owned,summary]=await Promise.all([
    getAcademy<{courses:Course[];identity_id?:string}>("/v1/academy/my-courses",request.signal),
    getAcademy<unknown>("/v1/academy/author/report",request.signal)
   ]);
   if(request.signal.aborted)return;
   setCourses(owned.courses);
   setReport(requireAcademyAuthorReport(summary,owned.identity_id));
  }catch(error){
   if(request.signal.aborted)return;
   setCourses([]);
   setReport(null);
   setNotice(error instanceof Error?error.message:"Недоступен сервис Academy");
  }finally{
   if(activeRequest.current===request&&!request.signal.aborted)setBusy(false);
  }
 },[]);
 useEffect(()=>{
  void refresh();
  const changed=()=>void refresh();
  const visibility=()=>{if(document.visibilityState==="visible")void refresh();else{activeRequest.current?.abort();setCourses([]);setReport(null);}};
  window.addEventListener("apgic:client-session-established",changed);document.addEventListener("visibilitychange",visibility);
  return ()=>{activeRequest.current?.abort();activeRequest.current=null;window.removeEventListener("apgic:client-session-established",changed);document.removeEventListener("visibilitychange",visibility);};
 },[refresh]);
 const pending=report?.totals?.pending_assessments??report?.courses.reduce((sum,c)=>sum+c.pending_assessments,0)??0;
 return <section className="how-section" id="specialist-academy" aria-labelledby="specialist-academy-title">
  <p className="section-kicker">Academy · Преподавание</p>
  <h2 id="specialist-academy-title">Мои курсы и ученики</h2>
  <p>Управляйте курсами и учениками в одном аккаунте. Редактирование и публикация выполняются в Academy.</p>
  <p role="status" aria-live="polite">{notice}</p>
  <div className="hero-actions">
   <a className="button-link primary-action" href="/academy?tab=courses&create=1">Создать курс</a>
   <a className="button-link secondary-action" href="/academy?tab=reviews">Проверить работы {pending>0?`(${pending})`:""}</a>
   <button type="button" onClick={()=>void refresh()} disabled={busy}>Обновить данные</button>
  </div>
  <div className="how-grid specialist-grid">
   <article className="panel specialist-academy-course-panel"><h3>Мои курсы <small>{report===null?"—":report.totals?.course_count??courses.length}</small></h3>
    <ul className="specialist-academy-course-list">{courses.map(c=><li key={c.id}>
      <div><strong>{c.title}</strong><span>Версия {c.version_no} · {courseStatus(c.state)}</span></div>
      <a href={academyCourseURL(c)} aria-label={`Открыть курс ${c.title}, версия ${c.version_no}`}>Открыть →</a>
    </li>)}</ul>
    {report!==null&&courses.length===0&&<p>Курсы пока не созданы.</p>}
    {report?.totals&&report.totals.course_count>courses.length&&<p>Показана первая страница. <a href="/academy?tab=courses">Открыть все курсы →</a></p>}
   </article>
   <article className="panel specialist-academy-summary"><h3>Мои ученики</h3>
    <p>Зачислено: {report?.totals?.enrollments??report?.courses.reduce((s,c)=>s+c.enrollments,0)??"—"}</p>
    <p>Завершили: {report?.totals?.completed??report?.courses.reduce((s,c)=>s+c.completed,0)??"—"}</p>
    {report&&!report.totals&&<p>Только доступная страница, общий итог не подтверждён.</p>}
    <a href="/academy?tab=reports">Ученики и результаты →</a>
   </article>
   <article className="panel specialist-academy-summary"><h3>Проверки и оплаты</h3>
    <p>Ожидают проверки: {report?pending:"—"}</p>
    {report?.gross_captures.length?report.gross_captures.map(item=>
     <p key={item.course_id+"-"+item.currency}>
      {courses.find(c=>c.id===item.course_id)?.title??"Курс"}: подтверждено оплат {item.captured_count};
      валовая сумма {item.captured_gross_minor} {item.currency} (минимальные денежные единицы).
      <br/>Из этих исторических оплат связаны с действующим зачислением и правом доступа: {item.active_count}, сумма исходных списаний {item.active_gross_minor} {item.currency}.
     </p>):<p>Подтверждённые оплаты курсов пока не отображаются.</p>}
    <details><summary>Что означают суммы?</summary><p>Это подтверждённые валовые списания Commerce, не доход к выплате. Возвраты, комиссии и расчёты с автором подтверждает только Finance. Суммы действующих зачислений не равны возвратам.</p></details>
   </article>
  </div>
 </section>;
}

