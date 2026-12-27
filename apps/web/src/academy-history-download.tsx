"use client";
import {useEffect,useRef,useState} from "react";
import {academyLearningHistoryPath,readAcademyHistoryText} from "../../../packages/contracts/src/academy-learning-history";
import {parseClientPersonalView} from "../../../packages/contracts/src/client-personal";

// One cross-device download surface: explicit action, current signed owner
// before and after the canonical snapshot, no retained file on account switch.
export default function AcademyHistoryDownload(){
 const [busy,setBusy]=useState(false),[status,setStatus]=useState(""),[error,setError]=useState("");
 const request=useRef<AbortController|null>(null);
 useEffect(()=>{
  const invalidate=()=>{request.current?.abort();request.current=null;setBusy(false);setStatus("");setError("");};
  window.addEventListener("apgic:client-session-established",invalidate);window.addEventListener("pagehide",invalidate);document.addEventListener("visibilitychange",invalidate);
  return()=>{window.removeEventListener("apgic:client-session-established",invalidate);window.removeEventListener("pagehide",invalidate);document.removeEventListener("visibilitychange",invalidate);request.current?.abort();request.current=null;};
 },[]);
 async function download(){
  if(request.current||document.visibilityState!=="visible")return;
  const ctrl=new AbortController();request.current=ctrl;setBusy(true);setError("");setStatus("");
  const current=()=>request.current===ctrl&&!ctrl.signal.aborted&&document.visibilityState==="visible";
  const timeout=setTimeout(()=>ctrl.abort(),15000);
  try{
   const readOwner=async()=>{const r=await fetch("/v1/client/personal",{credentials:"same-origin",cache:"no-store",redirect:"error",signal:ctrl.signal,headers:{Accept:"application/json"}});if(!r.ok||!current())throw Error("Подтверждённая сессия обучения недоступна.");return parseClientPersonalView(await r.json()).identity_id;};
   const owner=await readOwner();if(!current())return;
   const response=await fetch(academyLearningHistoryPath,{credentials:"same-origin",cache:"no-store",redirect:"error",signal:ctrl.signal,headers:{Accept:"application/json","X-Academy-History-Identity":owner}});
   if(response.status===413)throw Error("История превышает предел полного экспорта. Неполный файл не создан.");
   if(response.status===401||response.status===403)throw Error("Подтверждённая сессия обучения недоступна.");
   const content=await readAcademyHistoryText(response,owner,current);
   if((await readOwner())!==owner)throw Error("Аккаунт изменился. Проверьте сессию заново.");
   if(!current())return;
   const url=URL.createObjectURL(new Blob([content],{type:"application/json;charset=utf-8"}));
   try{const link=document.createElement("a");link.href=url;link.download="apgic-academy-history.json";document.body.appendChild(link);link.click();link.remove();}
   finally{window.setTimeout(()=>URL.revokeObjectURL(url),1000);}
   setStatus("История обучения выгружена полностью.");
  }catch(cause){if(request.current===ctrl)setError(ctrl.signal.aborted?"Экспорт не завершён. Повторите проверку.":cause instanceof Error&&cause.message.startsWith("ACADEMY_")?"Полную историю обучения подтвердить не удалось. Файл не создан.":cause instanceof Error?cause.message:"Файл не создан.");}
  finally{clearTimeout(timeout);if(request.current===ctrl){request.current=null;ctrl.abort();setBusy(false);}}
 }
 return <section aria-label="Экспорт истории обучения"><p>История ваших курсов и результатов оценивания, без ответов и материалов проверки. Отозванный доступ не восстанавливается экспортом.</p><button disabled={busy} onClick={()=>void download()}>Скачать историю обучения (JSON)</button>{busy&&<p role="status">Проверяем полную историю…</p>}{status&&<p role="status">{status}</p>}{error&&<p role="alert">{error}</p>}</section>;
}
