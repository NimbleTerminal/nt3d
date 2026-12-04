// Copyright (c) 2026 Neomantra Corp.

#ifndef NT3D_HOST_BRIDGE_H
#define NT3D_HOST_BRIDGE_H

#include <stdint.h>
#include <stdlib.h>

#ifdef __cplusplus
extern "C" {
#endif

void NT3DHostStart(int argc, char **argv);
void NT3DHostAttachLayer(uintptr_t layer, double cssW, double cssH, double ratio,
                         double top, double right, double bottom, double left);
void NT3DHostLayout(double cssW, double cssH, double ratio,
                    double top, double right, double bottom, double left);
void NT3DHostTouch(uint64_t touchID, int32_t kind, int32_t phase, int32_t primary,
                   double x, double y, double timestampSeconds);
void NT3DHostWheel(double x, double y, double deltaY, double timestampSeconds);
void NT3DHostKey(uint32_t hidUsage, uint32_t modifiers, int32_t down, int32_t repeat);
void NT3DHostLifecycle(int32_t hidden, double timestampSeconds);
void NT3DHostActive(int32_t active, double timestampSeconds);
int32_t NT3DHostFrame(double timestampSeconds);
uint64_t NT3DHostFailureSeq(void);
char *NT3DHostCopyFailure(void);

#ifdef __cplusplus
}
#endif

#endif
