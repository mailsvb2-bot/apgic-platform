"use client";
import {loadClientPersonal} from "./client-personal-api";
import {useEffect,useRef,useState} from "react";
import {bookingCalendarDownloadPath,bookingCalendarPagePath,liveEventCalendarDownloadPath,liveEventCalendarPagePath,privateCalendarSnapshotValid} from "../../../packages/contracts/src/booking-calendar-export";

export function BookingCalendarExportLink({bookingID}:{bookingID:string}){
 try{return <a href={bookingCalendarPagePath(bookingID)}>Экспорт в календарь (.ics)</a>;}catch{return null;}
}

export function LiveEventCalendarExportLink({eventID}:{eventID:string}){
 try{return <a href={liveEventCalendarPagePath(eventID)}>Экспорт в календарь (.ics)</a>;}catch{return null;}
}
export default function BookingCalendarExport({bookingID}:{bookingID:string}){return <CalendarSnapshotExport id={bookingID} kind="booking"/>;}
export function LiveEventCalendarExport({eventID}:{eventID:string}){return <CalendarSnapshotExport id={eventID} kind="live-event"/>;}
function CalendarSnapshotExport({id,kind}:{id:string;kind:"booking"|"live-event"}){
 const live=kind==="live-event";
 const [status,setStatus]=useState(""),[busy,setBusy]=useState(false);
 const request=useRef<AbortController|null>(null);
 useEffect(()=>{
  const clear=()=>{request.current?.abort();request.current=null;setBusy(false);setStatus("");};
  window.addEventListener("apgic:client-session-established",clear);window.addEventListener("pagehide",clear);document.addEventListener("visibilitychange",clear);
  return()=>{window.removeEventListener("apgic:client-session-established",clear);window.removeEventListener("pagehide",clear);document.removeEventListener("visibilitychange",clear);request.current?.abort();request.current=null;};
 },[id,kind]);
 let path:string|null=null;
 try{path=live?liveEventCalendarDownloadPath(id):bookingCalendarDownloadPath(id);}catch{/* invalid route never reaches API */}
 async function download(){
  if(!path||request.current||document.visibilityState!=="visible")return;
  const abort=new AbortController();request.current=abort;setBusy(true);setStatus("");
  try{
   const owner=live?(await loadClientPersonal("",abort.signal)).identity_id:undefined;
   if(abort.signal.aborted)return;
   const response=await fetch(path,{credentials:"include",cache:"no-store",redirect:"error",signal:abort.signal,headers:{Accept:"text/calendar",...(owner?{"X-Live-Identity":owner}:{})}});
   if(abort.signal.aborted)return;
   if(response.status===401||response.status===403)throw Error(live?"Войдите в APGIC как участник мероприятия.":"Войдите в APGIC как участник этой записи.");
   if(response.status===404)throw Error(live?"Подтверждённое участие недоступно вашему аккаунту.":"Запись недоступна вашему аккаунту.");
   if(response.status===409)throw Error(live?"Экспорт доступен только для действующего подтверждённого участия.":"Экспорт доступен только для действующей подтверждённой записи.");
   if(!response.ok||!response.headers.get("content-type")?.toLowerCase().startsWith("text/calendar"))throw Error("Сервер не подтвердил файл календаря.");
   const content=await response.text();
   if(abort.signal.aborted)return;
   if(live?!privateCalendarSnapshotValid(content,kind):content.length>2048||!content.startsWith("BEGIN:VCALENDAR\r\n")||!content.endsWith("END:VCALENDAR\r\n"))throw Error("Сервер не подтвердил файл календаря.");
   if(live&&(await loadClientPersonal("",abort.signal)).identity_id!==owner)throw Error("Аккаунт изменился. Проверьте участие заново.");
   if(abort.signal.aborted||document.visibilityState!=="visible")return;
   const url=URL.createObjectURL(new Blob([content],{type:"text/calendar;charset=utf-8"}));
   try{
    const anchor=document.createElement("a");anchor.href=url;anchor.download=live?"apgic-event.ics":"apgic-appointment.ics";document.body.appendChild(anchor);anchor.click();anchor.remove();
   }finally{window.setTimeout(()=>URL.revokeObjectURL(url),1000);}
   setStatus("Файл подготовлен. Откройте его в своём календаре.");
  }catch(error){if(!abort.signal.aborted)setStatus(error instanceof Error?error.message:"Не удалось получить календарь.");}
  finally{if(request.current===abort){request.current=null;setBusy(false);}}
 }
 return <main>
  <h1>{live?"Экспорт мероприятия в календарь":"Экспорт записи в календарь"}</h1>
  <p>Проверьте, что в браузере открыт ваш аккаунт APGIC. Файл содержит только дату и время и нейтральное название «Встреча».</p>
  <p>{live?"Это снимок подтверждённого участия, а не автоматическая синхронизация или разрешение на вход в эфир. Если мероприятие или участие отменено, удалите событие из своего календаря.":"Это снимок подтверждённой записи, а не автоматическая синхронизация. После переноса импортируйте обновлённый файл, после отмены удалите прежнее событие в своём календаре."}</p>
  <button type="button" disabled={busy||!path} onClick={()=>void download()}>Скачать актуальный файл .ics</button>
  {!path&&<p role="alert">Некорректная запись.</p>}
  {status&&<p role="status">{status}</p>}
  <p><a href="/personal">Личный кабинет</a>{" · "}{live?<a href={"/live-events/"+id}>Мероприятие</a>:<a href="/specialist">Кабинет специалиста</a>}</p>
 </main>;
}
