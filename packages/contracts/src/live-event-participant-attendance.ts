/** Historical participant evidence, not current admission or completion. */
export type ParticipantAttendance = "MEDIA_CONFIRMED"|"TRANSPORT_ONLY"|"UNVERIFIED";
export function requireParticipantAttendance(value:unknown):ParticipantAttendance|undefined{
 if(value===undefined)return undefined;
 if(value==="MEDIA_CONFIRMED"||value==="TRANSPORT_ONLY"||value==="UNVERIFIED")return value;
 throw new Error("LIVE_ATTENDANCE_INVALID");
}
export function participantAttendanceLine(value:unknown):string{
 switch(requireParticipantAttendance(value)){
  case "MEDIA_CONFIRMED":return "Участие подтверждено медиасервисом. Продолжительность и завершение не подтверждены.";
  case "TRANSPORT_ONLY":return "Зафиксировано подключение. Участие с работающим медиа не подтверждено.";
  case "UNVERIFIED":return "Подтверждения участия пока нет. Это не означает, что вы отсутствовали.";
  default:return "Сведения об участии недоступны.";
 }
}
