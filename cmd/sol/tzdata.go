package main

// The zone database inside the binary: the Android shell sets TZ to the phone's zone, and the
// node finds no readable zoneinfo there (the x86_64 emulator node is a linux build), so without
// it every local date would be UTC. About 450 KB; desktop systems still use their own copy first.
import _ "time/tzdata"
