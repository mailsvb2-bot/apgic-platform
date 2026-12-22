import React,{useCallback,useEffect,useRef,useState} from "react";
import {AppState,Linking,Pressable,Text,TextInput,View} from "react-native";
import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import {AcademyAccessError,academyOptional,academySessionRejected,academyReadWithDeadline} from "./mobile-academy-session.ts";
import {academyCanRequestEnrollment,academyEnrollmentIsActive,academyEnrollmentStillActive,readAcademyLearning} from "../../../packages/contracts/src/academy-access.ts";
import NativeAcademyLessonVideos,{type FetchManifest} from "./mobile-academy-videos.tsx";

export type NativeAcademyNotifications={enabled:boolean;learning_updates:boolean;assessment_results:boolean;certificate_updates:boolean};
export type NativeAcademyCourse={
 id:string;title:string;description:string;version_no:number;version_id:string;access_mode?:"FREE"|"PAID"|"UNLISTED";
};
export type NativeAcademyEnrollment={
 id:string;version_id:string;course_id?:string;course_title?:string;version_no?:number;state:"ACTIVE"|"COMPLETED"|"REVOKED";access_state?:"ACTIVE"|"REVOKED";
};
export type NativeAcademyLesson={
 id:string;title:string;kind:"READING"|"VIDEO"|"ASSESSMENT";body?:string;completed:boolean;available?:boolean;
};
export type NativeAcademyCertificate={
 verification_url:string;state:"ACTIVE"|"REVOKED";evidence_candidate_state:string;
};
export type NativeLearnerCertificate={
 id:string;enrollment_id:string;course_title:string;course_version:number;
 state:"ACTIVE"|"REVOKED";learning_access_state:"ACTIVE"|"REVOKED";
 verification_url:string;evidence_candidate_state:string;issued_at:string;
};
export type NativeAcademyAttempt={id:string;lesson_id:string;result:"PENDING"|"PASSED"|"FAILED";score?:number;attempt_no:number};
export type NativeAcademyCohort={id:string;label:string;capacity:number;members:number;starts_at?:string;is_member?:boolean};
export type NativeAcademyAppeal={id:string;attempt_id:string;state:string;reason:string};
type NativeAuthorCourse=NativeAcademyCourse&{state:string};
type NativeAuthorOutline={state:string;version_id:string;modules:{id:string;title:string;ordinal:number}[];lessons:(NativeAcademyLesson&{module_id:string;ordinal:number;passing_score?:number})[]};
type AcademyFetch=(url:string,init?:RequestInit)=>Promise<Response>;

export async function academyRequest<T>(
 path:string,method:"GET"|"POST"="GET",fetchImpl:AcademyFetch=fetch,origin=canonicalAPGICOrigin,body?:unknown,signal?:AbortSignal,
):Promise<T>{
 const response=await fetchImpl(new URL(path,origin).toString(),{
  method,credentials:"include",signal,headers:{"Accept":"application/json","Content-Type":"application/json"},
  body:body===undefined?undefined:JSON.stringify(body),
 });
 // Even a malformed 401 response must revoke the local view of identity data.
 let value:unknown;
 try{value=await response.json()}
 catch{
  if(!response.ok)throw new AcademyAccessError(response.status,"ACADEMY_UNAVAILABLE");
  throw new Error("ACADEMY_INVALID_RESPONSE");
 }
 if(!response.ok){
  const err=(value??{}) as {message_safe?:string;code?:string};
  throw new AcademyAccessError(response.status,err.message_safe||err.code||"ACADEMY_UNAVAILABLE");
 }
 return value as T;
}

const nativeVideoManifest:FetchManifest=(path,signal)=>academyRequest(path,"GET",fetch,canonicalAPGICOrigin,undefined,signal);

export function AcademySurface(){
 const [courses,setCourses]=useState<NativeAcademyCourse[]>([]);
 const [ownedCourses,setOwnedCourses]=useState<NativeAuthorCourse[]>([]);
 const [preview,setPreview]=useState<{course:NativeAuthorCourse;outline:NativeAuthorOutline}|null>(null);
 const [previewIndex,setPreviewIndex]=useState(0);
 const projectionEpoch=useRef(0);
 useEffect(()=>()=>{projectionEpoch.current++;},[]);
 // Revalidate the exact author outline while it is visible, including non-video lessons.
 useEffect(()=>{
  if(!preview)return;
  let disposed=false,checking=false;
  let controller:AbortController|null=null;
  const verify=async()=>{
   if(disposed||checking)return;
   checking=true;
   const request=new AbortController();controller=request;
   let timer:ReturnType<typeof setTimeout>|undefined;
   try{
    const outline=await Promise.race([
     academyRequest<NativeAuthorOutline>(`/v1/academy/courses/${encodeURIComponent(preview.course.id)}/versions/${encodeURIComponent(preview.course.version_id)}/outline`,"GET",fetch,canonicalAPGICOrigin,undefined,request.signal),
     new Promise<never>((_,reject)=>{timer=setTimeout(()=>{request.abort();reject(new Error("AUTHOR_PREVIEW_TIMEOUT"));},2000);})
    ]);
    if(disposed)return;
    if(outline.version_id!==preview.course.version_id||JSON.stringify(outline)!==JSON.stringify(preview.outline))throw new Error("AUTHOR_PREVIEW_CHANGED");
   }catch{
    if(!disposed){projectionEpoch.current++;setPreview(null);setOwnedCourses([]);setStatus("Предпросмотр закрыт: доступ или версия курса изменились. Откройте курс повторно.");}
   }finally{if(timer!==undefined)clearTimeout(timer);checking=false;controller=null;}
  };
  const interval=setInterval(()=>void verify(),1000);
  return ()=>{disposed=true;clearInterval(interval);controller?.abort();};
 },[preview]);
 const [verifiedCourseIDs,setVerifiedCourseIDs]=useState<string[]>([]);
 const [enrollments,setEnrollments]=useState<NativeAcademyEnrollment[]>([]);
 const [lessons,setLessons]=useState<NativeAcademyLesson[]>([]);
 const [selected,setSelected]=useState<NativeAcademyEnrollment|null>(null);
 const [certificate,setCertificate]=useState<NativeAcademyCertificate|null>(null);
 const [certificates,setCertificates]=useState<NativeLearnerCertificate[]>([]);
 const [attempts,setAttempts]=useState<NativeAcademyAttempt[]>([]);
 const [attemptHistoryUnavailable,setAttemptHistoryUnavailable]=useState(false);
 const [appeals,setAppeals]=useState<NativeAcademyAppeal[]>([]);
 const [appealsUnavailable,setAppealsUnavailable]=useState(false);
 const [cohorts,setCohorts]=useState<NativeAcademyCohort[]>([]);
 const [appealReasons,setAppealReasons]=useState<Record<string,string>>({});
 const [status,setStatus]=useState("Откройте каталог, чтобы посмотреть доступные курсы.");
 const [notifications,setNotifications]=useState<NativeAcademyNotifications|null>(null);
 const [busy,setBusy]=useState(false);
 const [assessmentAnswer,setAssessmentAnswer]=useState("");
 const clearLearning=useCallback(()=>{
  setSelected(null);setLessons([]);setCertificate(null);setAttempts([]);setAttemptHistoryUnavailable(false);
  setAppeals([]);setAppealsUnavailable(false);setCohorts([]);setAppealReasons({});setAssessmentAnswer("");
 },[]);
 useEffect(()=>{
  const subscription=AppState.addEventListener("change",state=>{
   if(state!=="active"){
    // A backgrounded screen may resume with a different signed account.
    // Close protected author and learner projections and invalidate reads.
    projectionEpoch.current++;setPreview(null);setOwnedCourses([]);setEnrollments([]);
    setVerifiedCourseIDs([]);setCertificates([]);setNotifications(null);clearLearning();
   }
  });
  return ()=>subscription.remove();
 },[clearLearning]);
 const act=useCallback(async(work:()=>Promise<void>)=>{
  setBusy(true);
  try{await work()}catch(error){
   if(academySessionRejected(error)){
    // The screen persists across native account/session changes. Never keep
    // previously fetched learner or purchase evidence when the server denies
    // the current signed session.
    projectionEpoch.current++;setCourses([]);setOwnedCourses([]);setPreview(null);setVerifiedCourseIDs([]);setEnrollments([]);setLessons([]);
    clearLearning();setCertificates([]);setNotifications(null);
    setStatus("Сессия завершилась. Войдите снова.");
   }else{
    setStatus(error instanceof Error?error.message:"Образовательный сервис недоступен.");
   }
  }finally{setBusy(false)}
 },[clearLearning]);
 const loadLearning=useCallback(async(e:NativeAcademyEnrollment)=>{
  const epoch=++projectionEpoch.current;
  setPreview(null);clearLearning();
  if(!academyEnrollmentIsActive(e))throw new Error("Доступ к обучению не подтверждён. Обновите список курсов.");
  const read=<T,>(path:string,essential:boolean)=>academyReadWithDeadline(
   signal=>academyRequest<T>(path,"GET",fetch,canonicalAPGICOrigin,undefined,signal),essential?15000:5000);
  try{
   const {lessons:data,history,review,groups}=await readAcademyLearning<NativeAcademyLesson,NativeAcademyAttempt,NativeAcademyAppeal,NativeAcademyCohort>(e.id,read);
   if(epoch!==projectionEpoch.current||AppState.currentState!=="active")return;
   setSelected(e);setLessons(data);setAttempts(history.items);setAttemptHistoryUnavailable(!history.ok);
   setAppeals(review.items);setAppealsUnavailable(!review.ok);setCohorts(groups.items);setCertificate(null);
   setStatus(history.ok&&review.ok&&groups.ok?"Ваш прогресс синхронизируется с APGIC.":"Уроки доступны. Дополнительные сведения временно недоступны.");
  }catch(error){
   if(epoch!==projectionEpoch.current)return;
   clearLearning();throw error;
  }
 },[clearLearning]);
 return <View style={{gap:12,marginTop:16,padding:16,borderWidth:1,borderRadius:14}}
  accessibilityLabel="APGIC Academy">
  <Text style={{fontSize:22,fontWeight:"700"}}>Курсы и обучение</Text>
  <Text>Один учебный профиль на iOS, Android и Web. Сертификат не равен квалификации.</Text>
  <Text accessibilityRole="alert">{status}</Text>
  <Pressable accessibilityRole="button" disabled={busy}
   onPress={()=>void act(async()=>{
    const value=await academyRequest<NativeAcademyNotifications>("/v1/academy/me/notifications");
    setNotifications(value);
   })}><Text>Настройки учебных уведомлений</Text></Pressable>
  {notifications&&<View style={{gap:8}}>
   {(["enabled","learning_updates","assessment_results","certificate_updates"] as const).map(field=>
    <Pressable key={field} accessibilityRole="checkbox" accessibilityState={{checked:notifications[field]}}
     onPress={()=>setNotifications(prev=>prev?{...prev,[field]:!prev[field]}:prev)}>
     <Text>{notifications[field]?"☑":"☐"} {{enabled:"Разрешить уведомления",learning_updates:"Новые уроки",assessment_results:"Оценки",certificate_updates:"Сертификаты"}[field]}</Text>
    </Pressable>)}
   <Pressable accessibilityRole="button" disabled={busy}
    onPress={()=>void act(async()=>{
     const saved=await academyRequest<NativeAcademyNotifications>(
      "/v1/academy/me/notifications","POST",fetch,canonicalAPGICOrigin,notifications);
     setNotifications(saved);setStatus("Настройки уведомлений сохранены.");
    })}><Text>Сохранить согласия</Text></Pressable>
  </View>}
  <Pressable accessibilityRole="button" disabled={busy}
   onPress={()=>void act(async()=>{
    const epoch=++projectionEpoch.current;setPreview(null);setOwnedCourses([]);
    const data=await academyRequest<{courses:NativeAuthorCourse[]}>("/v1/academy/my-courses");
    if(epoch!==projectionEpoch.current||AppState.currentState!=="active")return;
    setOwnedCourses(data.courses);
    setStatus(data.courses.length?"Выберите собственный курс для просмотра.":"У вас пока нет авторских курсов.");
   })} style={{minHeight:48,borderWidth:1,borderRadius:9,padding:12}}>
   <Text>Мои курсы (автор)</Text>
  </Pressable>
  {ownedCourses.map(course=><View key={course.id+":"+course.version_id} style={{gap:6,padding:8}}>
   <Text style={{fontWeight:"700"}}>{course.title} · версия {course.version_no}</Text>
   <Pressable accessibilityRole="button" disabled={busy} style={{minHeight:48,justifyContent:"center"}}
    onPress={()=>void act(async()=>{
     const epoch=++projectionEpoch.current;setPreview(null);clearLearning();
     const outline=await academyRequest<NativeAuthorOutline>(`/v1/academy/courses/${encodeURIComponent(course.id)}/versions/${encodeURIComponent(course.version_id)}/outline`);
     if(outline.version_id!==course.version_id||!["DRAFT","PUBLISHED"].includes(outline.state)||!Array.isArray(outline.modules)||!Array.isArray(outline.lessons))throw new Error("Не удалось подтвердить версию курса.");
     if(epoch!==projectionEpoch.current||AppState.currentState!=="active")return;
     setPreviewIndex(0);setPreview({course,outline});setStatus("Предпросмотр автора. Учебный прогресс не записывается.");
    })}><Text>{course.state==="PUBLISHED"?"Посмотреть курс":"Предпросмотр"}</Text></Pressable>
  </View>)}
  {preview&&<View accessibilityLabel="Предпросмотр курса" style={{gap:12,padding:12,borderWidth:1,borderRadius:12}}>
   <Text style={{fontSize:20,fontWeight:"700"}}>{preview.course.title}</Text>
   <Text>{preview.course.description}</Text>
   <Text>Режим автора · версия {preview.course.version_no}. Без покупок и зачислений.</Text>
   <Pressable accessibilityRole="button" onPress={()=>{projectionEpoch.current++;setPreview(null);}}><Text>← Закрыть предпросмотр</Text></Pressable>
   {(()=>{
    const ordered=[...preview.outline.modules].sort((a,b)=>a.ordinal-b.ordinal).flatMap(m=>preview.outline.lessons.filter(l=>l.module_id===m.id).sort((a,b)=>a.ordinal-b.ordinal).map(lesson=>({module:m.title,lesson})));
    const current=ordered[previewIndex];
    if(!current)return <Text>В курсе пока нет уроков.</Text>;
    const {lesson}=current;
    return <View style={{gap:8}}>
     {ordered.map((entry,i)=><Pressable key={entry.lesson.id} accessibilityRole="button" accessibilityState={{selected:i===previewIndex}} onPress={()=>setPreviewIndex(i)}><Text>{entry.module} · {entry.lesson.title}</Text></Pressable>)}
     <Text>Урок {previewIndex+1} из {ordered.length}</Text>
     <Text style={{fontWeight:"700"}}>{lesson.title}</Text>
     {lesson.kind==="READING"&&<Text>{lesson.body}</Text>}
     {lesson.kind==="VIDEO"&&<NativeAcademyLessonVideos key={preview.course.version_id+":"+lesson.id} authorVersionId={preview.course.version_id} lessonId={lesson.id} available={true} requestManifest={nativeVideoManifest}/>}
     {lesson.kind==="ASSESSMENT"&&<View><Text>{lesson.body}</Text><Text>Проходной балл: {lesson.passing_score??"—"}. Ответы в предпросмотре не отправляются.</Text></View>}
     <Pressable accessibilityRole="button" disabled={previewIndex===0} onPress={()=>setPreviewIndex(i=>i-1)}><Text>← Предыдущий урок</Text></Pressable>
     <Pressable accessibilityRole="button" disabled={previewIndex===ordered.length-1} onPress={()=>setPreviewIndex(i=>i+1)}><Text>Следующий урок →</Text></Pressable>
    </View>;
   })()}
  </View>}
  <Pressable accessibilityRole="button" disabled={busy}
   onPress={()=>void act(async()=>{
    const [data,access]=await Promise.all([
     academyRequest<{courses:NativeAcademyCourse[]}>("/v1/academy/courses"),
     academyOptional(
     academyRequest<{course_ids:string[]}>("/v1/academy/me/course-access"),
     {course_ids:[] as string[]})
    ]);
    setCourses(data.courses);setVerifiedCourseIDs(access.course_ids);
    setStatus(data.courses.length?"Выберите курс.":"Опубликованных курсов нет.");
   })} style={{minHeight:48,borderWidth:1,borderRadius:9,padding:12}}>
   <Text>Каталог курсов</Text>
  </Pressable>
  <Pressable accessibilityRole="button" disabled={busy}
   onPress={()=>void act(async()=>{
    const epoch=projectionEpoch.current;
    try{
     const data=await academyRequest<{enrollments:NativeAcademyEnrollment[]}>("/v1/academy/my-enrollments");
     if(epoch!==projectionEpoch.current||AppState.currentState!=="active")return;
     if(!Array.isArray(data.enrollments))throw new Error("Некорректный список зачислений.");
     setEnrollments(data.enrollments);
     if(selected&&!academyEnrollmentStillActive(selected,data.enrollments)){
      projectionEpoch.current++;clearLearning();setStatus("Доступ к открытому курсу больше не подтверждён.");return;
     }
     setStatus(data.enrollments.length?"Продолжайте обучение.":"Зачислений пока нет.");
    }catch(error){
     if(epoch!==projectionEpoch.current)return;
     projectionEpoch.current++;setEnrollments([]);clearLearning();throw error;
    }
   })} style={{minHeight:48,borderWidth:1,borderRadius:9,padding:12}}>
   <Text>Мои обучения</Text>
  </Pressable>
  <Pressable accessibilityRole="button" disabled={busy}
   onPress={()=>void act(async()=>{
    const data=await academyRequest<{certificates:NativeLearnerCertificate[]}>("/v1/academy/me/certificates");
    setCertificates(data.certificates);
    setStatus(data.certificates.length?"Ваши выданные сертификаты.":"Сертификатов пока нет.");
   })} style={{minHeight:48,borderWidth:1,borderRadius:9,padding:12}}>
   <Text>Мои сертификаты</Text>
  </Pressable>
  {certificates.map(item=><View key={item.id} style={{gap:6,padding:8}}>
   <Text>{item.course_title} · версия {item.course_version} · {item.state==="REVOKED"?"Сертификат отозван":"Сертификат действует"}</Text>
   <Text>Доступ к урокам: {item.learning_access_state==="ACTIVE"?"активен":"отозван"}</Text>
   <Pressable accessibilityRole="link" onPress={()=>void act(async()=>{
    if(!item.verification_url.startsWith("/v1/academy/certificates/verify/")){
     throw new Error("Некорректная ссылка сертификата.");
    }
    await Linking.openURL(new URL(item.verification_url,canonicalAPGICOrigin).toString());
   })}><Text>Проверить сертификат</Text></Pressable>
  </View>)}
  {courses.map(course=><View key={course.id} style={{gap:6,padding:8}}>
   <Text style={{fontWeight:"700"}}>{course.title}</Text>
   <Text>{course.description}</Text>
   <Text>Версия {course.version_no}</Text>
   {academyCanRequestEnrollment(course,verifiedCourseIDs)?<Pressable accessibilityRole="button" disabled={busy} style={{minHeight:48,justifyContent:"center"}}
    onPress={()=>void act(async()=>{
     const e=await academyRequest<NativeAcademyEnrollment>(
      `/v1/academy/courses/${encodeURIComponent(course.id)}/enroll`,"POST");
     await loadLearning(e);
    })}><Text>{course.access_mode==="FREE"?"Начать бесплатно":"Открыть по подтверждённому праву"}</Text></Pressable>:
    <Text>Для записи нужна подтверждённая покупка через Commerce. Мобильный кабинет не создаёт оплату или доступ самостоятельно.</Text>}
  </View>)}
  {enrollments.map(item=><Pressable key={item.id} accessibilityRole="button" disabled={busy||!academyEnrollmentIsActive(item)}
   style={{minHeight:48,justifyContent:"center"}}
   onPress={()=>void act(()=>loadLearning(item))}>
   <Text>{item.access_state==="REVOKED"?"Доступ отозван":"Продолжить"} {item.course_title||"Курс"} · версия {item.version_no??"—"} · {item.state}</Text>
  </Pressable>)}
  {selected&&<View style={{gap:12}}>
   {attemptHistoryUnavailable&&<Text accessibilityRole="alert">История заданий временно недоступна. Чтение доступно; отправка задания и апелляции заблокированы до проверки.</Text>}
   <Text style={{fontWeight:"700"}}>Учебные потоки</Text>
   {cohorts.length===0&&<Text>Для этой версии курса потоки не объявлены.</Text>}
   {cohorts.map(cohort=><View key={cohort.id} style={{gap:5}}>
    <Text>{cohort.label} · {cohort.members} из {cohort.capacity} мест</Text>
    {cohort.is_member?<Text>Вы уже записаны</Text>:<Pressable accessibilityRole="button"
     disabled={busy||cohort.members>=cohort.capacity}
     onPress={()=>void act(async()=>{
      await academyRequest(`/v1/academy/cohorts/${encodeURIComponent(cohort.id)}/join`,
       "POST",fetch,canonicalAPGICOrigin,{enrollment_id:selected.id});
      await loadLearning(selected);
      setStatus("Вы записаны в учебный поток.");
     })}><Text>Записаться в поток</Text></Pressable>}
   </View>)}
   {lessons.map(lesson=><View key={lesson.id} style={{gap:8}}>
    <Text style={{fontWeight:"700"}}>{lesson.title}{lesson.completed?" ✓":""}</Text>
    {lesson.available===false&&<Text>Урок пока не открыт или его срок завершился.</Text>}
    {lesson.kind==="READING"&&lesson.available!==false&&<Text>{lesson.body}</Text>}
    {lesson.kind==="VIDEO"&&<NativeAcademyLessonVideos key={`${selected.id}:${lesson.id}`} enrollmentId={selected.id} lessonId={lesson.id} available={lesson.available!==false&&selected.state!=="REVOKED"&&selected.access_state!=="REVOKED"} requestManifest={nativeVideoManifest}/>}
    {lesson.kind==="ASSESSMENT"&&lesson.available!==false&&<View style={{gap:8}}>
      {attempts.filter(a=>a.lesson_id===lesson.id).map(a=><Text key={a.id}>Попытка {a.attempt_no}: {a.result==="PENDING"?"Ожидает проверки":a.result==="PASSED"?"Зачтено":"Не зачтено"}{a.score!==undefined?` · оценка ${a.score}`:""}</Text>)}
      {attempts.filter(a=>a.lesson_id===lesson.id&&(a.result==="FAILED"||a.result==="PASSED")).map(a=>
       <View key={`appeal-${a.id}`} style={{gap:6}}>
        {appeals.some(x=>x.attempt_id===a.id)
         ?<Text>Апелляция: {appeals.find(x=>x.attempt_id===a.id)?.state}</Text>
         :appealsUnavailable?<Text>История апелляций недоступна. Повторная подача временно заблокирована.</Text>:<>
          <TextInput multiline accessibilityLabel="Причина апелляции"
           value={appealReasons[a.id]||""}
           onChangeText={value=>setAppealReasons(prev=>({...prev,[a.id]:value}))}
           placeholder="Почему требуется независимая проверка?"
           style={{borderWidth:1,borderRadius:8,minHeight:72,padding:8}}/>
          <Pressable accessibilityRole="button" disabled={busy||attemptHistoryUnavailable||(appealReasons[a.id]||"").trim().length<10}
           onPress={()=>void act(async()=>{
            await academyRequest(
             `/v1/academy/attempts/${encodeURIComponent(a.id)}/appeals`,"POST",
             fetch,canonicalAPGICOrigin,{reason:appealReasons[a.id]});
            await loadLearning(selected);
            setStatus("Апелляция подана на независимый пересмотр.");
           })}><Text>Подать апелляцию</Text></Pressable>
         </>}
       </View>)}
      <Text>Письменная работа оценивается преподавателем. Нельзя оценить себя самостоятельно.</Text>
      <TextInput multiline accessibilityLabel="Ответ на письменное задание"
       value={assessmentAnswer} onChangeText={setAssessmentAnswer}
       style={{borderWidth:1,borderRadius:9,minHeight:90,padding:10}}
       placeholder="Напишите ответ"/>
      <Pressable accessibilityRole="button" disabled={busy||attemptHistoryUnavailable||!assessmentAnswer.trim()||attempts.some(a=>a.lesson_id===lesson.id&&(a.result==="PENDING"||a.result==="PASSED"))}
       style={{minHeight:48,justifyContent:"center"}}
       onPress={()=>void act(async()=>{
        const attempt=await academyRequest<{id:string}>(
         `/v1/academy/enrollments/${encodeURIComponent(selected.id)}/assessments/${encodeURIComponent(lesson.id)}/attempts`,
         "POST",fetch,canonicalAPGICOrigin,{response:assessmentAnswer});
        setAssessmentAnswer("");
        await loadLearning(selected);
        setStatus(`Работа отправлена на проверку: ${attempt.id}`);
       })}><Text>Отправить задание на оценку</Text></Pressable>
     </View>}
    {lesson.kind==="READING"&&lesson.available!==false&&!lesson.completed&&<Pressable accessibilityRole="button"
     disabled={busy} style={{minHeight:48,justifyContent:"center"}}
     onPress={()=>void act(async()=>{
      await academyRequest(
       `/v1/academy/enrollments/${encodeURIComponent(selected.id)}/lessons/${encodeURIComponent(lesson.id)}/complete`,"POST");
      await loadLearning(selected);
     })}><Text>Отметить прочитанным</Text></Pressable>}
   </View>)}
   <Pressable accessibilityRole="button" disabled={busy} style={{minHeight:48,justifyContent:"center"}}
    onPress={()=>void act(async()=>{
     const cert=await academyRequest<NativeAcademyCertificate>(
      `/v1/academy/enrollments/${encodeURIComponent(selected.id)}/complete`,"POST");
     setCertificate(cert);setStatus("Завершение зафиксировано в APGIC.");
    })}><Text>Завершить курс</Text></Pressable>
   {certificate&&<Text>Сертификат: {certificate.verification_url} · {certificate.evidence_candidate_state}</Text>}
  </View>}
 </View>;
}
