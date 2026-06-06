// Точка входа для бандла: выставляем SDK в глобальные переменные окна,
// чтобы локальный (same-origin) скрипт работал внутри Discord без внешнего CDN.
import { DiscordSDK, DiscordSDKMock, patchUrlMappings } from "@discord/embedded-app-sdk";

window.DiscordSDK = DiscordSDK;
window.DiscordSDKMock = DiscordSDKMock;
window.patchUrlMappings = patchUrlMappings;
