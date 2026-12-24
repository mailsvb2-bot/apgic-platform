import React,{useLayoutEffect,useRef,useState} from "react";
import {Pressable,Text,TextInput,View} from "react-native";
import {localMinuteToISO,rescheduleLabels,type RescheduleRequest} from "../../../packages/contracts/src/booking-reschedule-request.ts";
import {decideReschedule,proposeReschedule,readReschedules,rescheduleKey,type RescheduleSession} from "./booking-reschedule-client.ts";

const action={padding:12,borderWidth:1,borderRadius:8,minHeight:48};
export default function NativeReschedulePanel({baseURL,sessionCookie,bookingID,onChanged,onSessionLost}:RescheduleSession&{bookingID:string;onChanged:(start:string)=>void;onSessionLost:()=>void}){
 const [open,setOpen]=useState(false),[time,setTime]=useState(""),[rows,setRows]=useState<RescheduleRequest[]>([]),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const epoch=useRef(0),working=useRef(false),retry=useRef<{start:string;key:string}|null>(null);
 useLayoutEffect(()=>{epoch.current++;working.current=false;retry.current=null;setOpen(false);setRows([]);setTime("");setBusy(false);setError("");return()=>{epoch.current++;};},[bookingID,baseURL,sessionCookie]);
 const session={baseURL,sessionCookie};
 useLayoutEffect(()=>{
  let alive=true;
  const poll=async()=>{
   if(working.current)return;
   const e=epoch.current,current=()=>alive&&e===epoch.current;
   try{const items=await readReschedules({baseURL,sessionCookie},bookingID,current);if(current())setRows(items);}
   catch(cause){if(current()&&cause instanceof Error&&cause.message==="RESCHEDULE_SESSION_LOST"){setRows([]);setOpen(false);onSessionLost();}}
  };
  void poll();const timer=setInterval(()=>void poll(),60000);return()=>{alive=false;clearInterval(timer);};
 },[baseURL,sessionCookie,bookingID]);
 const incoming=rows.filter(q=>q.state==="PENDING"&&!q.mine).length;

 const run=async(op:(current:()=>boolean)=>Promise<void>)=>{
  if(working.current)return;working.current=true;const e=++epoch.current,current=()=>e===epoch.current;
  setError("");setBusy(true);
  try{await op(current);}catch(cause){if(current()){if(cause instanceof Error&&cause.message==="RESCHEDULE_SESSION_LOST"){setOpen(false);setRows([]);onSessionLost();}else setError(cause instanceof Error?cause.message:"Не удалось выполнить действие.");}}
  finally{if(current()){working.current=false;setBusy(false);}}
 };
 const refresh=async(current:()=>boolean)=>{const items=await readReschedules(session,bookingID,current);if(current())setRows(items);};
 return <View style={{gap:7,paddingVertical:8}}>
  <Pressable accessibilityRole="button" disabled={busy} style={action} onPress={()=>{if(open){setOpen(false);setRows([]);}else{setOpen(true);void run(refresh);}}}><Text>{open?"Скрыть предложения":"Перенести консультацию / предложения"}</Text></Pressable>
  {incoming>0&&<Text accessibilityRole="summary">На согласование: {incoming}</Text>}
  {open&&<>
   <Text>Новая дата и время (часовой пояс устройства). Запись и оплата сохраняются до согласия другой стороны. Перенос возможен до начала встречи с действующим защитным интервалом 15 минут.</Text>
   <TextInput accessibilityLabel="Новая дата и время" placeholder="2027-01-15 14:37" value={time} onChangeText={setTime} style={{padding:12,borderWidth:1,borderRadius:8}}/>
   <Pressable accessibilityRole="button" disabled={busy} style={action} onPress={()=>void run(async current=>{
    const start=localMinuteToISO(time.trim().replace(" ","T"));
    if(retry.current?.start!==start){const key=await rescheduleKey(session,bookingID,current);if(!current())return;retry.current={start,key};}
    await proposeReschedule(session,bookingID,retry.current!.key,start,current);
    if(!current())return;retry.current=null;setTime("");await refresh(current);
   })}><Text>Предложить перенос</Text></Pressable>
   <Pressable accessibilityRole="button" disabled={busy} style={action} onPress={()=>void run(refresh)}><Text>Обновить предложения</Text></Pressable>
   {error&&<Text accessibilityRole="alert">{error}</Text>}
   {rows.map(row=><View key={row.id} style={{gap:5}}>
    <Text>{row.mine?"Ваше предложение":"Предложение второй стороны"}: {new Date(row.original_start).toLocaleString("ru-RU")} → {new Date(row.proposed_start).toLocaleString("ru-RU")}. {rescheduleLabels[row.state]}</Text>
    {row.state==="PENDING"&&(row.mine?["CANCELLED"] as const:["ACCEPTED","DECLINED"] as const).map(decision=><Pressable key={decision} accessibilityRole="button" disabled={busy} style={action} onPress={()=>void run(async current=>{
      const result=await decideReschedule(session,bookingID,row,decision,current);
      if(!current())return;await refresh(current);if(current()&&decision==="ACCEPTED")onChanged(result.proposed_start);
    })}><Text>{{ACCEPTED:"Согласиться",DECLINED:"Отклонить",CANCELLED:"Отозвать"}[decision]}</Text></Pressable>)}
   </View>)}
  </>}
 </View>;
}
