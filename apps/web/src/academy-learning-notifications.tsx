"use client";
import {useEffect,useRef,useState} from "react";
import {academyPreferenceLabels,academyLearningNoticeLabels,readAcademyNoticePreferences,saveAcademyNoticePreferences,readAcademyLearningNoticePage,refreshAcademyLearningNoticePageAfterPreferenceSave,normalizeAcademyNoticePreferences,type AcademyNoticePreferences,type AcademyLearningNoticePage,type AcademyNoticeRequest} from "../../../packages/contracts/src/academy-learning-notices";

export default function AcademyLearningNotifications(){
 const [prefs,setPrefs]=useState<AcademyNoticePreferences|null>(null),[page,setPage]=useState<AcademyLearningNoticePage|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState(""),[status,setStatus]=useState("");
 const owner=useRef<string|undefined>(undefined),active=useRef<AbortController|null>(null),path=useRef<string[]>([""]);
 useEffect(()=>{
  const reset=()=>{active.current?.abort();active.current=null;owner.current=undefined;path.current=[""];setPrefs(null);setPage(null);setBusy(false);setError("");setStatus("");};
  window.addEventListener("apgic:client-session-established",reset);window.addEventListener("pagehide",reset);document.addEventListener("visibilitychange",reset);
  return()=>{window.removeEventListener("apgic:client-session-established",reset);window.removeEventListener("pagehide",reset);document.removeEventListener("visibilitychange",reset);active.current?.abort();active.current=null;};
 },[]);
 async function load(kind:"prefs"|"save"|"history"){
  if(active.current||document.visibilityState!=="visible")return;
  const expected=owner.current,draft=prefs,wasOpen=page!==null;const ctrl=new AbortController();active.current=ctrl;setBusy(true);setError("");setStatus("");setPage(null);
  const current=()=>active.current===ctrl&&!ctrl.signal.aborted&&document.visibilityState==="visible";
  const timer=setTimeout(()=>ctrl.abort(),10000);
  const request:AcademyNoticeRequest=async(path,init)=>{if(!current())throw Error("ACADEMY_NOTICE_SESSION_CHANGED");const r=await fetch(path,{...init,credentials:"same-origin",cache:"no-store",redirect:"error",signal:ctrl.signal});const value=r.ok?await r.json():null;if(!current())throw Error("ACADEMY_NOTICE_SESSION_CHANGED");return {status:r.status,ok:r.ok,value};};
  try{
   if(kind==="prefs"){const r=await readAcademyNoticePreferences(request,expected);if(current()){owner.current=r.identity;setPrefs(r.preferences);}}
   else if(kind==="save"&&draft&&expected){const r=await saveAcademyNoticePreferences(request,expected,draft);const history=wasOpen&&current()?await refreshAcademyLearningNoticePageAfterPreferenceSave(request,r):undefined;if(current()){owner.current=r.identity;setPrefs(r.preferences);setStatus("Настройки уведомлений сохранены.");if(wasOpen){path.current=[""];setPage(history??null);if(history===null)setError("История уведомлений временно недоступна.");}}}
   else if(kind==="history"){const r=await readAcademyLearningNoticePage(request,path.current.at(-1)??"",expected);if(current()){owner.current=r.identity_id;setPage(r);}}
  }catch{if(active.current===ctrl){setPrefs(null);setPage(null);owner.current=undefined;path.current=[""];setStatus("");setError("Не удалось подтвердить уведомления текущего аккаунта. Повторите проверку.");}}
  finally{clearTimeout(timer);if(active.current===ctrl){active.current=null;setBusy(false);ctrl.abort();}}
 }
 return <section aria-label="Уведомления об обучении"><h3>Уведомления об обучении</h3><p>Записи создаются только для выбранных категорий. Внешняя доставка не настроена; оценки и содержание работы в уведомлениях не показываются.</p>
  <button type="button" disabled={busy} onClick={()=>void load("prefs")}>Настроить уведомления</button>
  {prefs&&<form onSubmit={event=>{event.preventDefault();void load("save");}}>{(Object.keys(academyPreferenceLabels) as (keyof AcademyNoticePreferences)[]).map(field=><label key={field}><input type="checkbox" disabled={busy||field!=="enabled"&&!prefs.enabled} checked={prefs[field]} onChange={event=>setPrefs(prev=>prev?normalizeAcademyNoticePreferences({...prev,[field]:event.target.checked}):prev)}/>{academyPreferenceLabels[field]}</label>)}<button disabled={busy}>Сохранить согласия</button></form>}
  <button type="button" disabled={busy} onClick={()=>{path.current=[""];void load("history")}}>Проверить уведомления об обучении</button>
  {status&&<p role="status">{status}</p>}{error&&<p role="alert">{error}</p>}
  {page&&<>{!page.enabled?<p>Уведомления об обучении отключены.</p>:page.items.length===0?<p>В выбранных категориях уведомлений пока нет.</p>:<ul>{page.items.map(item=><li key={item.id}><strong>{academyLearningNoticeLabels[item.purpose]}</strong><p>{item.course_title} · {new Date(item.created_at).toLocaleString("ru-RU")}</p><p>Уведомление создано. Внешняя доставка не настроена.</p></li>)}</ul>}
   <button type="button" disabled={busy||path.current.length<2} onClick={()=>{path.current.pop();void load("history")}}>Предыдущая страница уведомлений</button>
   <button type="button" disabled={busy||!page.next_cursor} onClick={()=>{if(page.next_cursor){path.current.push(page.next_cursor);void load("history")}}}>Следующая страница уведомлений</button></>}
 </section>;
}
