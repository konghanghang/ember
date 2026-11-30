<script setup lang="ts">
import Navbar from '../components/home/Navbar.vue'
import HeroSection from '../components/home/HeroSection.vue'
import FeaturesSection from '../components/home/FeaturesSection.vue'
import Footer from '../components/home/Footer.vue'
</script>

<template>
  <div class="relative flex min-h-screen flex-col overflow-x-hidden bg-[linear-gradient(180deg,#f8f5f2_0%,#f6efea_40%,#f3e6df_70%,#f7f3f0_100%)] text-gray-900">
    <Navbar />

    <main class="flex-grow">
      <HeroSection />
      <FeaturesSection />
    </main>

    <Footer />
  </div>
</template>
