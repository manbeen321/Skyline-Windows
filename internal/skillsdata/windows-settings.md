---
name: windows-settings
description: Change Windows 10 settings such as volume, dark mode, display, Bluetooth, Wi-Fi or default apps.
apps: SystemSettings.exe, control.exe
words: \b(dark mode|light mode|volume|mute|brightness|wi-?fi|bluetooth|default browser|settings|display|wallpaper|taskbar)\b
---
- For audio volume or mute requests, use the direct set_volume tool when offered instead of opening Settings.
- For Windows Settings pages, you can open ms-settings: URIs directly via open, e.g.:
  - open "ms-settings:colors"; (Dark/Light mode)
  - open "ms-settings:defaultapps"; (Default browser & apps)
  - open "ms-settings:display"; (Display & scale)
  - open "ms-settings:network-wifi"; (Wi-Fi)
  - open "ms-settings:bluetooth"; (Bluetooth)
  - open "ms-settings:storagesense"; (Storage)
- Check whether a toggle is already on/off before pressing it.
- Never change Windows Defender, Firewall, password, or privacy security toggles without marking the press with !.
