import React,{useCallback,useEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,TextInput,View} from "react-native";
import {academyAppealQueuePath,academyAppealDecision,academyAppealDecisionPath,academyAppealReceiptMatches,academyAppealDefinitiveRejection,watchAcademyAppealQueue,type AcademyAppealDecision,type AcademyAppealReviewWork} from "../../../packages/contracts/src/academy-access.ts";
import {academyReadWithDeadline} from "./mobile-academy-session.ts";

type Request=<T>(path:string,method:"GET"|"POST",body:unknown,signal:AbortSignal)=>Promise<T>;
export default function NativeAcademyAppealReview({request}:{request:Request}){
 const [open,setOpen]=useState(false),[items,setItems]=useState<AcademyAppealReviewWork[]>([]);
 const [draft,setDraft]=useState<string|null>(null),[evidence,setEvidence]=useState("");
 const [pending,setPending]=useState<AcademyAppealDecision|null>(null),[busy,setBusy]=useState(false),[notice,setNotice]=useState("");
 const generation=useRef(0),running=useRef(false);
 const close=useCallback(()=>{
  generation.current++;running.current=false;setOpen(false);setItems([]);setDraft(null);setEvidence("");setPending(null);setBusy(false);
 },[]);
 useEffect(()=>{
  const subscription=AppState.addEventListener("change",state=>{if(state!=="active"){close();setNotice("");}});
  return ()=>{subscription.remove();generation.current++;};
 },[close]);
 useEffect(()=>{
  if(!open||busy||pending)return;
  const epoch=generation.current;
  return watchAcademyAppealQueue(signal=>request(academyAppealQueuePath,"GET",undefined,signal),
   ()=>epoch===generation.current&&AppState.currentState==="active",
   list=>{setItems(list);if(draft&&!list.some(item=>item.id===draft&&item.state==="UNDER_REVIEW")){setDraft(null);setEvidence("");}},
   ()=>{close();setNotice("Очередь апелляций не подтверждена. Нужны действующие полномочия независимого проверяющего.");});
 },[open,busy,pending,draft,close,request]);
 const submit=async(work?:AcademyAppealReviewWork,decision?:AcademyAppealDecision["input"]["decision"])=>{
  if(running.current||!open||AppState.currentState!=="active")return;
  let exact:AcademyAppealDecision;
  try {exact=pending??academyAppealDecision(work!,decision!,decision==="UNDER_REVIEW"?"":evidence);}
  catch{setNotice("Выберите решение и укажите основание.");return;}
  running.current=true;const epoch=++generation.current;
  setPending(exact);setBusy(true);setItems([]);setDraft(null);setEvidence("");
  try{
   const receipt=await academyReadWithDeadline(signal=>request(academyAppealDecisionPath(exact),"POST",exact.input,signal),15000);
   if(epoch!==generation.current)return;
   if(!academyAppealReceiptMatches(exact,receipt))throw new Error("ACADEMY_UNCONFIRMED_APPEAL_RECEIPT");
   setPending(null);setNotice(exact.input.decision==="UNDER_REVIEW"?"Апелляция принята на независимый пересмотр.":"Решение по апелляции подтверждено. Исходная оценка сохранена.");
  }catch(error){
   if(epoch!==generation.current)return;
   if(academyAppealDefinitiveRejection(error)){close();setNotice("Решение отклонено сервером. Откройте очередь заново.");}
   else setNotice("Ответ не подтверждён. Повторите проверку того же решения.");
  }finally{if(epoch===generation.current){running.current=false;setBusy(false);}}
 };
 return <View accessibilityLabel="Независимый пересмотр" style={{gap:8}}>
  <Text style={{fontWeight:"700"}}>Апелляции на оценку</Text>
  <Text>Независимый пересмотр не меняет первоначальную оценку.</Text>
  {!open?<Pressable accessibilityRole="button" onPress={()=>{generation.current++;setNotice("");setOpen(true);}}><Text>Открыть независимый пересмотр</Text></Pressable>:
   <Pressable accessibilityRole="button" onPress={()=>{close();setNotice("");}}><Text>Закрыть пересмотр</Text></Pressable>}
  {notice?<Text accessibilityRole="alert">{notice}</Text>:null}
  {open&&pending?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void submit()}><Text>Проверить то же решение по апелляции</Text></Pressable>:open&&items.map(item=><View key={item.id} style={{gap:6}}>
   <Text>{item.course_title} — {item.lesson_title}</Text>
   <Text>Исходная оценка: {item.original_score}/100 · {item.original_result} · {item.rubric_version}</Text>
   {item.state==="SUBMITTED"?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void submit(item,"UNDER_REVIEW")}><Text>Принять апелляцию</Text></Pressable>:<>
    <Text>Причина: {item.reason}</Text><Text>{item.response_text}</Text><Text>Основание первоначальной оценки: {item.original_evidence_ref||"не указано"}</Text>
    {draft!==item.id?<Pressable accessibilityRole="button" onPress={()=>{setDraft(item.id);setEvidence("");}}><Text>Рассмотреть эту апелляцию</Text></Pressable>:<>
     <TextInput accessibilityLabel="Основание независимого решения" value={evidence} maxLength={2000} onChangeText={setEvidence}/>
     <Pressable accessibilityRole="button" disabled={busy||!evidence.trim()} onPress={()=>void submit(item,"UPHELD")}><Text>Удовлетворить апелляцию</Text></Pressable>
     <Pressable accessibilityRole="button" disabled={busy||!evidence.trim()} onPress={()=>void submit(item,"REJECTED")}><Text>Отклонить апелляцию</Text></Pressable>
    </>}
   </>}
  </View>)}
  {open&&!pending&&!items.length&&<Text>Ожидание подтверждённой очереди или нет доступных апелляций.</Text>}
 </View>;
}
