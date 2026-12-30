#pragma once
#include <stdint.h>

enum { SiteOutside, SiteTeams, SiteIdentity, SiteDefender };
enum { EventStart, EventNavigate, EventNetwork, EventManual, EventSample, EventError, EventDismiss };
enum { LogStatus, LogStart, LogStop };

void TeamsAttach(uintptr_t window, const char *home, const char *probe, const char *network);
void TeamsResume(void);
