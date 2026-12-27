import React,{useCallback,useEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {educationalOutcomeLabel,readEducationalOutcomes,watchEducationalOutcomes,type EducationalOutcomePage,type OutcomeKind,type OutcomeRequest} from "../../../packages/contracts/src/academy-educational-outcomes.ts";

export default function NativeAcademyEducationalOutcomes({kind,request}:{kind:OutcomeKind;request:OutcomeRequest}){
 const title=kind==="GRADE"?"История моих оценок":"История решений по апелляциям";
 const [open,setOpen]=useState(false),[page,setPage]=useState<EducationalOutcomePage|null>(null),[after,setAfter]=useState(""),[selected,setSelected]=useState(""),[previous,setPrevious]=useState<string[]>([]),[notice,setNotice]=useState("");
 const epoch=useRef(0),owner=useRef<string|undefined>(undefined);
 const close=useCallback(()=>{epoch.current++;owner.current=undefined;setOpen(false);setPage(null);setAfter("");setSelected("");setPrevious([]);},[]);
 useEffect(()=>{
  const listener=AppState.addEventListener("change",state=>{if(state!=="active"){close();setNotice("")}});
  return()=>{listener.remove();epoch.current++};
 },[close]);
 useEffect(()=>{
  if(!open)return;const generation=epoch.current;
  return watchEducationalOutcomes(signal=>readEducationalOutcomes(request,kind,owner.current,selected?"":after,selected,signal),
   ()=>epoch.current===generation&&AppState.currentState==="active",
   value=>{owner.current=value.identity_id;setPage(value);setNotice("")},
   ()=>{close();setNotice("История не подтверждена. Проверьте текущую учётную запись и полномочия.")});
 },[open,kind,after,selected,close,request]);
 function navigate(nextAfter:string,stack:string[]){epoch.current++;setPage(null);setSelected("");setAfter(nextAfter);setPrevious(stack);}
 function select(id:string){epoch.current++;setPage(null);setSelected(id);}
 return <View accessibilityLabel={title} style={{gap:8}}>
  <Text style={{fontWeight:"700"}}>{title}</Text>
  {!open?<Pressable accessibilityRole="button" onPress={()=>{epoch.current++;setNotice("");setOpen(true)}}><Text>Открыть {title.toLowerCase()}</Text></Pressable>:<Pressable accessibilityRole="button" onPress={()=>{close();setNotice("")}}><Text>Закрыть {title.toLowerCase()}</Text></Pressable>}
  {notice?<Text accessibilityRole="alert">{notice}</Text>:null}
  {open&&(!page?<Text>Проверяем полномочия и историю.</Text>:<>
   {selected&&<Pressable accessibilityRole="button" onPress={()=>{epoch.current++;setPage(null);setSelected("")}}><Text>Назад к истории</Text></Pressable>}
   {page.items.length===0&&<Text>Завершённых решений пока нет.</Text>}
   {page.items.map(item=><View key={item.id} style={{gap:4}}>
    <Text>{item.course_title} — {item.lesson_title}</Text>
    <Text>Попытка {item.attempt_no} · {educationalOutcomeLabel(item.decision)} · Исходная оценка: {item.original_score}/100 · {new Date(item.decided_at).toLocaleString("ru-RU")}</Text>
    {selected?<Text>Подтверждённое решение. ID: {item.id}. Основание: {item.evidence_ref||"не указано"}. Исходная оценка сохранена.</Text>:<Pressable accessibilityRole="button" onPress={()=>select(item.id)}><Text>Проверить решение</Text></Pressable>}
   </View>)}
   {!selected&&previous.length>0&&<Pressable accessibilityRole="button" onPress={()=>navigate(previous.at(-1)??"",previous.slice(0,-1))}><Text>Более новые решения</Text></Pressable>}
   {!selected&&page.next_cursor&&<Pressable accessibilityRole="button" onPress={()=>navigate(page.next_cursor??"",[...previous,after])}><Text>Более ранние решения</Text></Pressable>}
  </>)}
 </View>;
}
