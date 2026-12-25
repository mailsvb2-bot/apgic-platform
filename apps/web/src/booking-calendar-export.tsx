"use client";
import {useEffect,useRef,useState} from "react";
import {bookingCalendarDownloadPath,bookingCalendarPagePath} from "../../../packages/contracts/src/booking-calendar-export";

export function BookingCalendarExportLink({bookingID}:{bookingID:string}){
 try{return <a href={bookingCalendarPagePath(bookingID)}>Экспорт в календарь (.ics)</a>;}catch{return null;}
}

export default function BookingCalendarExport({bookingID}:{bookingID:string}){
 const [status,setStatus]=useState(""),[busy,setBusy]=useState(false);
 const request=useRef<AbortController|null>(null);
 useEffect(()=>()=>{request.current?.abort();request.current=null;},[bookingID]);
 let path:string|null=null;
 try{path=bookingCalendarDownloadPath(bookingID);}catch{/* invalid route never reaches API */}
 async function download(){
  if(!path||request.current)return;
  const abort=new AbortController();request.current=abort;setBusy(true);setStatus("");
  try{
   const response=await fetch(path,{credentials:"include",cache:"no-store",signal:abort.signal,headers:{Accept:"text/calendar"}});
   if(abort.signal.aborted)return;
   if(response.status===401||response.status===403)throw Error("Войдите в APGIC как участник этой записи.");
   if(response.status===404)throw Error("Запись недоступна вашему аккаунту.");
   if(response.status===409)throw Error("Экспорт доступен только для действующей подтверждённой записи.");
   if(!response.ok||!response.headers.get("content-type")?.toLowerCase().startsWith("text/calendar"))throw Error("Сервер не подтвердил файл календаря.");
   const content=await response.text();
   if(abort.signal.aborted)return;
   if(content.length>2048||!content.startsWith("BEGIN:VCALENDAR\r\n")||!content.endsWith("END:VCALENDAR\r\n"))throw Error("Сервер не подтвердил файл календаря.");
   const url=URL.createObjectURL(new Blob([content],{type:"text/calendar;charset=utf-8"}));
   try{
    const anchor=document.createElement("a");anchor.href=url;anchor.download="apgic-appointment.ics";document.body.appendChild(anchor);anchor.click();anchor.remove();
   }finally{window.setTimeout(()=>URL.revokeObjectURL(url),1000);}
   setStatus("Файл подготовлен. Откройте его в своём календаре.");
  }catch(error){if(!abort.signal.aborted)setStatus(error instanceof Error?error.message:"Не удалось получить календарь.");}
  finally{if(request.current===abort){request.current=null;setBusy(false);}}
 }
 return <main>
  <h1>Экспорт записи в календарь</h1>
  <p>Проверьте, что в браузере открыт ваш аккаунт APGIC. Файл содержит только дату и время и нейтральное название «Встреча».</p>
  <p>Это снимок подтверждённой записи, а не автоматическая синхронизация. После переноса импортируйте обновлённый файл, после отмены удалите прежнее событие в своём календаре.</p>
  <button type="button" disabled={busy||!path} onClick={()=>void download()}>Скачать актуальный файл .ics</button>
  {!path&&<p role="alert">Некорректная запись.</p>}
  {status&&<p role="status">{status}</p>}
  <p><a href="/personal">Личный кабинет</a>{" · "}<a href="/specialist">Кабинет специалиста</a></p>
 </main>;
}
