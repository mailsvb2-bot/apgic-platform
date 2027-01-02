import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,TextInput,View} from "react-native";
import {bookingReportEligible} from "../../../packages/contracts/src/booking-service-report.ts";
import {specialistWorkspaceGroups,specialistWorkspaceEntryState,specialistConsultationMayInspect,specialistConsultationMayEnter,type SpecialistWorkspaceView,type SpecialistWorkspaceEntry} from "../../../packages/contracts/src/specialist-workspace.ts";
import {readNativeSpecialistCalendarWorkspace,inspectNativeSpecialistCalendarConsultation} from "./native-specialist-workspace.ts";
import NativeSpecialistAvailability from "./native-specialist-availability.tsx";
import {calendarMonth,calendarDay,calendarDateLabel} from "../../../packages/contracts/src/specialist-calendar.ts";
import type {RescheduleSession} from "./booking-reschedule-client.ts";
import type {MediaObservation} from "./diagnostics-center.ts";
import NativeReschedulePanel from "./native-reschedule-panel.tsx";
import NativeConsultationAccess from "./native-consultation-access.tsx";
import NativeBookingServiceReport from "./native-booking-service-report.tsx";

const button={padding:12,borderWidth:1,borderRadius:8,minHeight:48};
type Props=RescheduleSession&{consultationEnabled:boolean;onMediaObservation?:(value:MediaObservation|null)=>void};

export default function NativeSpecialistReschedules({baseURL,sessionCookie,consultationEnabled,onMediaObservation}:Props){
 const [open,setOpen]=useState(false),[month,setMonth]=useState(()=>calendarMonth("UTC")),[view,setView]=useState<SpecialistWorkspaceView|null>(null),[zone,setZone]=useState("UTC");
 const [selected,setSelected]=useState<string|null>(null),[inspected,setInspected]=useState(false),[error,setError]=useState(""),[busy,setBusy]=useState(false);
 const epoch=useRef(0),owner=useRef<string|undefined>(undefined),opened=useRef(false),monthRef=useRef(month);
 const active=()=>AppState.currentState==="active";
 const clear=useCallback((forget=false)=>{epoch.current++;if(forget)owner.current=undefined;setView(null);setSelected(null);setInspected(false);setBusy(false);},[]);
 const fail=useCallback((cause:unknown)=>{clear();setError(cause instanceof Error&&cause.message==="WORKSPACE_CONTEXT_CHANGED"?"Кабинет изменился. Закройте и откройте его заново.":"Не удалось подтвердить записи специалиста. Повторите проверку.");},[clear]);
 const load=useCallback(async(m:string|undefined)=>{
  if(!active()||!opened.current)return;
  clear();setError("");setBusy(true);
  const e=epoch.current,current=()=>epoch.current===e&&active()&&opened.current;
  try{
   const fresh=await readNativeSpecialistCalendarWorkspace({baseURL,sessionCookie},m,current,owner.current);
   if(current()){owner.current=fresh.identity_id;setZone(fresh.calendar_timezone??"UTC");const target=fresh.calendar_month??m??calendarMonth("UTC");monthRef.current=target;setMonth(target);setView(fresh);}
  }catch(cause){if(current())fail(cause);}
  finally{if(current())setBusy(false);}
 },[baseURL,sessionCookie,clear,fail]);
 useLayoutEffect(()=>{
  opened.current=false;clear(true);setOpen(false);setError("");
  const sub=AppState.addEventListener("change",state=>{
   clear();
   if(state==="active"&&opened.current)void load(monthRef.current);
  });
  return()=>{sub.remove();opened.current=false;epoch.current++;};
 },[baseURL,sessionCookie,load,clear]);
 const choose=async(id:string)=>{
  if(!view||!owner.current||busy||!active())return;
  const expected=owner.current;clear();setError("");setBusy(true);
  const e=epoch.current,current=()=>epoch.current===e&&active()&&opened.current;
  try{
   const fresh=await readNativeSpecialistCalendarWorkspace({baseURL,sessionCookie},monthRef.current,current,expected);
   if(!current())return;
   const entry=fresh.entries.find(x=>x.booking_id===id);
   if(!entry)throw Error("WORKSPACE_CONTEXT_CHANGED");
   setZone(fresh.calendar_timezone??"UTC");setView(fresh);setSelected(id);setInspected(false);
  }catch(cause){if(current())fail(cause);}
  finally{if(current())setBusy(false);}
 };
 const inspect=async(id:string)=>{
  if(!owner.current||busy||!active())return;
  const expected=owner.current,e=++epoch.current,current=()=>epoch.current===e&&active()&&opened.current;
  setBusy(true);setError("");setInspected(false);
  try{
   const result=await inspectNativeSpecialistCalendarConsultation({baseURL,sessionCookie},monthRef.current,id,expected,current);
   if(current()){setZone(result.view.calendar_timezone??"UTC");setView(result.view);setSelected(id);setInspected(true);}
  }catch(cause){if(current())fail(cause);}
  finally{if(current())setBusy(false);}
 };
 const changeMonth=(value:string)=>{monthRef.current=value;clear();setError("");setMonth(value);};
 const groups=specialistWorkspaceGroups(view?.entries??[]);
 const selectedEntry=view?.entries.find(entry=>entry.booking_id===selected);
 const session={baseURL,sessionCookie};
 const format=(s:string)=>calendarDateLabel(s,zone);
 const label=(e:SpecialistWorkspaceEntry)=>format(e.starts_at)+" · "+specialistWorkspaceEntryState(e);
 function group(title:string,entries:SpecialistWorkspaceEntry[]){
  return <View style={{gap:6}}><Text style={{fontWeight:"700"}}>{title} ({entries.length})</Text>{entries.length===0?<Text>Нет записей.</Text>:entries.map(entry=><Pressable key={entry.booking_id} style={button} accessibilityRole="button" disabled={busy} onPress={()=>void choose(entry.booking_id!)}><Text>{label(entry)}</Text><Text>Открыть запись</Text></Pressable>)}</View>;
 }
 return <View style={{gap:8}} accessibilityLabel="Кабинет консультаций специалиста">
  <NativeSpecialistAvailability {...session}/>
  <Pressable accessibilityRole="button" style={button} onPress={()=>{if(open){opened.current=false;clear(true);setOpen(false);setError("");}else{opened.current=true;setOpen(true);void load(undefined);}}}>
   <Text>{open?"Закрыть календарь консультаций":"Для специалистов: мои записи и календарь"}</Text>
  </Pressable>
  {open&&<>
   <Text>Подтверждённое сервером расписание. Наличие записи не означает оплату или допуск в комнату.</Text>
    <Text>Часовой пояс календаря: {zone}</Text>
   <TextInput accessibilityLabel="Месяц консультаций" value={month} onChangeText={changeMonth} maxLength={7} style={{padding:12,borderWidth:1,borderRadius:8}}/>
   <Pressable accessibilityRole="button" disabled={busy} style={button} onPress={()=>void load(month)}><Text>Показать записи</Text></Pressable>
   {busy&&<Text accessibilityRole="summary">Проверяем записи…</Text>}{error&&<Text accessibilityRole="alert">{error}</Text>}
   {view&&!selectedEntry&&<>{group("Предстоящие записи",groups.upcoming)}{group("Ожидают подтверждения",groups.pending)}{group("Завершённые консультации",groups.completed)}{group("Другие записи и история",groups.history)}</>}
   {selectedEntry&&<View key={view!.identity_id+":"+selectedEntry.booking_id} style={{gap:8}} accessibilityLabel="Выбранная запись специалиста">
    <Pressable accessibilityRole="button" style={button} onPress={()=>{setSelected(null);setInspected(false);void load(monthRef.current);}}><Text>Вернуться к записям</Text></Pressable>
    <Text>{label(selectedEntry)}</Text><Text>Начало: {format(selectedEntry.starts_at)} · окончание: {format(selectedEntry.ends_at)}</Text>
    {specialistConsultationMayEnter(selectedEntry)&&<NativeReschedulePanel expectedIdentity={view!.identity_id} {...session} bookingID={selectedEntry.booking_id!} startsAt={selectedEntry.starts_at} endsAt={selectedEntry.ends_at} onChanged={appointment=>{const m=calendarDay(appointment.starts_at,zone).slice(0,7);changeMonth(m);void load(m);}} onSessionLost={()=>fail(Error("WORKSPACE_CONTEXT_CHANGED"))} onUnavailable={()=>void load(monthRef.current)}/>}
    {bookingReportEligible(selectedEntry.booking_state??"")&&<NativeBookingServiceReport {...session} bookingID={selectedEntry.booking_id!} role="SPECIALIST"/>}
    {specialistConsultationMayInspect(selectedEntry)&&!inspected&&<Pressable accessibilityRole="button" style={button} disabled={busy} onPress={()=>void inspect(selectedEntry.booking_id!)}><Text>Проверить консультацию</Text></Pressable>}
    {inspected&&<NativeConsultationAccess key={selectedEntry.booking_id+":specialist"} {...session} ownedBookingID={selectedEntry.booking_id!} expectedRole="SPECIALIST" expectedIdentity={view!.identity_id} enabled={consultationEnabled} reviewOnly={!specialistConsultationMayEnter(selectedEntry)} parentReportAvailable onMediaObservation={onMediaObservation} onAccessLost={()=>fail(Error("WORKSPACE_CONTEXT_CHANGED"))} onClose={()=>{setInspected(false);void load(monthRef.current);}}/>}
   </View>}
  </>}
 </View>;
}
